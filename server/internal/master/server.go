// Package master serves the dashboard and browser API and owns the gRPC
// listeners that agents connect to. Fleet state lives in internal/fleet.
package master

import (
	"context"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ss497254/gloski/internal/actions"
	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/agentdist/builds"
	"github.com/ss497254/gloski/internal/auth"
	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/logstore"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/metrics"
	"github.com/ss497254/gloski/internal/observability"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/scripts"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/internal/tailnet"
	"github.com/ss497254/gloski/internal/webui"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

// Tower owns the control tower state, HTTP API, and agent connections.
type Tower struct {
	cfg           *config.Config
	db            *database.Database
	fleetSvc      *fleet.Registry
	fleetEvents   *fleet.EventHub
	auth          *auth.Service
	installer     *provisioning.Installer
	dist          *agentdist.Dist
	agentBinary   string // agent binary beside the master, if any
	tailnetClient *tailnet.Client
	router        http.Handler
	version       string
	name          string
	startedAt     time.Time
	webDir        string
	webFS         fs.FS
	indexHTML     []byte
	ctx           context.Context
	cancel        context.CancelFunc
	stop          chan struct{}
	done          chan struct{}

	agentService      *agentstream.Service
	agentGRPCServer   *grpc.Server
	agentSocketPath   string
	listenersMu       sync.Mutex
	listeners         []net.Listener
	agentBoundAddrs   []string
	warnMu            sync.Mutex
	warnedOn          map[string]bool
	localAgentProcess *localAgent
	lifecycle         *lifecycle

	deviceAPI    *deviceHandlers
	deployAPI    *deployHandlers
	fleetAPI     *fleetHandlers
	dashboardAPI *dashboardHandlers
	scriptAPI    *scriptHandlers

	// fileOps holds copies and moves between devices (memory only).
	fileOps *fileOpManager
	// directTransfersOff turns off direct device-to-device copies (tower
	// setting direct_transfers, on by default), so every copy between
	// devices goes through the master.
	directTransfersOff atomic.Bool

	checkStore   *checks.Store
	actionStore  *actions.Store
	metricStore  *metrics.Store
	logStore     *logstore.Store // nil if logs.db could not be opened
	scriptStore  *scripts.Store
	reconciler   *serviceReconciler
	scheduler    *taskScheduler
	healthRunner *serviceHealthRunner

	// Last time someone opened the dashboard or a device. Native probes stop
	// when nobody is watching; metric sampling and heartbeats do not.
	statsMu         sync.Mutex
	lastStatsAccess time.Time

	// Read-only state for the self-test. Maintenance records whether its last
	// run succeeded; self-test runs keep three runtime points for a trend.
	maintenanceRunMu   sync.Mutex
	maintenanceMu      sync.Mutex
	lastMaintenance    time.Time
	lastMaintenanceErr error

	deployTimeoutSec     atomic.Int64
	agentGRPCURLOverride atomic.Value // string; empty means derive from Tailscale
	// Settings the dashboard can change at runtime; see tower_settings.go.
	allowedOriginsList atomic.Pointer[[]string]
	probeConfig        atomic.Pointer[[]config.ProbeDefinition]
	probes             atomic.Pointer[probeRunner] // nil when no probe is configured
}

// New opens the database and wires the HTTP API, gRPC listeners, and local agent.
func New(cfg *config.Config, version string) (*Tower, error) {
	db, err := database.Open(cfg.MasterDBPath())
	if err != nil {
		return nil, fmt.Errorf("failed to open master database: %w", err)
	}

	fleetSvc, err := fleet.NewRegistry(db, cfg.Master, version, cfg.DataDir)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize device registry: %w", err)
	}

	authSvc, err := auth.NewService(cfg)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize auth service: %w", err)
	}

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "gloski-tower"
	}

	ctx, cancel := context.WithCancel(context.Background())

	metricStore := metrics.NewStore()
	agentService, err := agentstream.New(db, fleetSvc, metricStore, version, cfg.Master.HeartbeatInterval, filepath.Join(cfg.DataDir, "job-logs"))
	if err != nil {
		cancel()
		db.Close()
		return nil, fmt.Errorf("failed to initialize agent service: %w", err)
	}

	fleetSvc.SetOnline(agentService.Connected)

	grpcServer := grpc.NewServer(
		grpc.MaxRecvMsgSize(32<<20),
		grpc.MaxSendMsgSize(32<<20),
		// Agents ping every 20 seconds; allow that, and ping back so a
		// vanished agent is noticed without waiting on TCP timeouts.
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 20 * time.Second, Timeout: 10 * time.Second}),
	)
	agentv1.RegisterAgentServer(grpcServer, agentService)

	agentBinary := resolveAgentBinary(cfg.Master.AgentBinary)
	dist := agentdist.New(builds.FS, agentBinary)

	// A master killed mid-backup leaves a .tmp- snapshot behind. Clean it at
	// startup too, not only after a successful backup.
	if strings.TrimSpace(cfg.DataDir) != "" {
		if err := pruneOldBackups(filepath.Join(cfg.DataDir, backupDirName), maxBackupsKept); err != nil {
			logger.Warn("Failed to clean backup temp dirs at startup: %v", err)
		}
	}

	t := &Tower{
		dist:            dist,
		agentBinary:     agentBinary,
		cfg:             cfg,
		db:              db,
		fleetSvc:        fleetSvc,
		fleetEvents:     fleet.NewEventHub(),
		auth:            authSvc,
		installer:       provisioning.NewInstaller(dist, cfg.Master.SSHKeyFile, tailnet.KnownHostsPath(cfg.DataDir)),
		tailnetClient:   tailnet.New(cfg.Tailscale.Socket),
		version:         version,
		name:            hostname,
		startedAt:       time.Now().UTC(),
		ctx:             ctx,
		cancel:          cancel,
		stop:            make(chan struct{}),
		done:            make(chan struct{}),
		agentService:    agentService,
		agentGRPCServer: grpcServer,
		checkStore:      checks.NewStore(),
		actionStore:     actions.NewStore(db),
		metricStore:     metricStore,
		scriptStore:     scripts.NewStore(db),
	}
	t.openLogStore()
	t.reconciler = newServiceReconciler(t.scriptStore, fleetSvc, agentService, t.stop)
	t.scheduler = newTaskScheduler(t.scriptStore, fleetSvc, agentService, t.stop)
	t.healthRunner = newServiceHealthRunner(t.scriptStore, agentService, t.reconciler, t.stop)
	dispatchLocks := &deviceDispatchLocker{}
	t.scheduler.dispatchLocks = dispatchLocks
	broadcastScript := func(scriptID string, deleted bool) {
		if deleted {
			t.fleetEvents.BroadcastTopic("scripts", fleet.Event{Type: "script.deleted", ScriptID: scriptID})
			return
		}
		if sc, err := t.scriptStore.Get(scriptID); err == nil {
			t.fleetEvents.BroadcastTopic("scripts", fleet.Event{Type: "script.updated", ScriptID: scriptID, Script: sc})
		}
	}
	t.reconciler.onChange = func(scriptID string) { broadcastScript(scriptID, false) }
	t.scheduler.onChange = func(scriptID string) { broadcastScript(scriptID, false) }
	t.healthRunner.onChange = func(scriptID string) { broadcastScript(scriptID, false) }

	syncStatsStreams := func() {
		wantFleet := t.fleetEvents.HasTopicSubscribers("fleet:stats")
		agentService.SyncStatsStreams(func(deviceID string) int {
			if wantFleet || t.fleetEvents.HasTopicSubscribers("stats:"+deviceID) {
				return 2
			}
			return 0
		})
	}

	agentService.SetLifecycleHooks(
		func(deviceID string) {
			t.reconciler.Wake()
			syncStatsStreams()
		},
		func(jobID string) { t.reconciler.handleJobFinish(jobID) },
	)
	agentService.SetEventHooks(
		func(delta jobs.LogDelta) {
			t.fleetEvents.BroadcastTopic("job_logs:"+delta.JobID, fleet.Event{
				Type:  "job.log",
				JobID: delta.JobID,
				Delta: delta,
			})
		},
		func(deviceID string, job *jobs.Job, deletedID string) {
			if deletedID != "" {
				t.fleetEvents.BroadcastTopic("jobs:"+deviceID, fleet.Event{
					Type:     "job.deleted",
					DeviceID: deviceID,
					JobID:    deletedID,
				})
				return
			}
			if job == nil {
				return
			}
			t.fleetEvents.BroadcastTopic("jobs:"+deviceID, fleet.Event{
				Type:     "job.updated",
				DeviceID: deviceID,
				JobID:    job.ID,
				Job:      job,
			})
			if job.Status == jobs.JobFailed || job.Status == jobs.JobAbandoned {
				t.fleetEvents.Broadcast(fleet.Event{
					Type:     "notification",
					DeviceID: deviceID,
					JobID:    job.ID,
					Notification: &fleet.Notification{
						Level:    "error",
						Title:    "Job " + job.Status,
						Message:  job.Error,
						DeviceID: deviceID,
						JobID:    job.ID,
						ScriptID: job.ScriptID,
					},
				})
			}
		},
		func(deviceID string, stats *system.Stats) {
			t.fleetEvents.BroadcastTopics([]string{"stats:" + deviceID, "fleet:stats"}, fleet.Event{
				Type:     "device.stats",
				DeviceID: deviceID,
				Stats:    stats,
			})
		},
	)
	t.fleetEvents.SetTopicsChangedHook(syncStatsStreams)
	t.fleetEvents.SetSubscribeHook(func(topic string, reply func(fleet.Event)) {
		if strings.HasPrefix(topic, "stats:") {
			deviceID := strings.TrimPrefix(topic, "stats:")
			t.touchStatsAccess()
			if dev, err := fleetSvc.Get(deviceID); err == nil && dev.Stats != nil {
				reply(fleet.Event{
					Type:     "device.stats",
					DeviceID: deviceID,
					Stats:    dev.Stats,
				})
			}
			return
		}
		if topic == fileOpTopic {
			t.fileOps.replayTo(reply)
			return
		}
		if topic == "fleet:stats" {
			t.touchStatsAccess()
			if list, err := fleetSvc.List(); err == nil {
				for i := range list {
					if list[i].Status == fleet.StatusOnline && list[i].Stats != nil {
						reply(fleet.Event{
							Type:     "device.stats",
							DeviceID: list[i].ID,
							Stats:    list[i].Stats,
						})
					}
				}
			}
		}
	})
	t.scriptAPI = &scriptHandlers{
		scripts:       t.scriptStore,
		fleetSvc:      fleetSvc,
		agentService:  agentService,
		reconciler:    t.reconciler,
		dispatchLocks: dispatchLocks,
		onChange:      broadcastScript,
	}
	t.fileOps = newFileOpManager(func(view fileOpView) {
		t.fleetEvents.BroadcastTopic(fileOpTopic, fleet.Event{Type: "file_op.updated", Operation: view})
	})
	t.deviceAPI = &deviceHandlers{
		agentService: agentService,
		fleetSvc:     fleetSvc,
		metricStore:  metricStore,
		transfers:    make(map[string]*transfer),
		touchStats:   t.touchStatsAccess,
	}
	t.deviceAPI.fileOps = t.fileOps
	t.deviceAPI.lifetime = ctx
	t.deviceAPI.directTransfers = func() bool { return !t.directTransfersOff.Load() }
	t.deployAPI = &deployHandlers{
		fleetSvc:         fleetSvc,
		installer:        t.installer,
		actionStore:      t.actionStore,
		tailnetClient:    t.tailnetClient,
		agentService:     agentService,
		dist:             dist,
		agentBinary:      agentBinary,
		agentGRPCURL:     t.agentGRPCURL,
		agentURLOverride: t.currentAgentGRPCURL,
		ctx:              ctx,
	}
	t.fleetAPI = &fleetHandlers{
		name:          hostname,
		version:       version,
		startedAt:     t.startedAt,
		port:          cfg.Port,
		fleetSvc:      fleetSvc,
		fleetEvents:   t.fleetEvents,
		agentService:  agentService,
		installer:     t.installer,
		dist:          dist,
		tailnetClient: t.tailnetClient,
		hasLocalAgent: func() bool { return t.localAgentProcess != nil },
		deviceTarget:  t.deployAPI.deviceTarget,
		towerInfo:     t.towerInfoPayload,
		updateConfig:  t.applyTowerSettings,
		runMaint:      t.runMaintenanceNow,
		forgetDevice: func(deviceID string) {
			_, _ = t.checkStore.DeleteDevice(ctx, deviceID)
			t.metricStore.DeleteDevice(deviceID)
		},
		ctx: ctx,
	}
	t.dashboardAPI = &dashboardHandlers{
		fleetSvc:     fleetSvc,
		agentService: agentService,
		checkStore:   func() *checks.Store { return t.checkStore },
		startedAt:    t.startedAt,
		touchStats:   t.touchStatsAccess,
		dataDir:      cfg.DataDir,
		masterDBPath: cfg.MasterDBPath(),
		db:           db,
		dist:         dist,
		maintenance:  t.maintenanceState,
		logReady:     func() bool { return t.logStore != nil },
		agentAddrs: func() []string {
			t.listenersMu.Lock()
			defer t.listenersMu.Unlock()
			return append([]string(nil), t.agentBoundAddrs...)
		},
		agentURL:      t.agentGRPCURL,
		agentOverride: t.currentAgentGRPCURL,
		agentPort:     cfg.Master.AgentGRPCPort,
		installer:     t.installer,
		tailnetClient: t.tailnetClient,
		ctx:           ctx,
	}

	if cfg.Master.DeployTimeout > 0 {
		t.deployTimeoutSec.Store(int64(cfg.Master.DeployTimeout))
	} else {
		t.deployTimeoutSec.Store(120)
	}
	if validAgentGrace(cfg.Master.AgentGrace) {
		t.agentService.SetMasterGrace(cfg.Master.AgentGrace)
	} else {
		logger.Warn("Ignoring agent_grace %d: it must be between %d and %d seconds", cfg.Master.AgentGrace, minAgentGrace, maxAgentGrace)
	}
	if observability.Valid(cfg.ObservabilityLevel) {
		observability.Set(cfg.ObservabilityLevel)
	}
	// The heartbeat hook always exists; it runs whichever probes the current
	// settings define, so a probe added on the Settings page starts at once.
	agentService.SetHeartbeatHook(func(deviceID string) {
		runner := t.probes.Load()
		if runner == nil || !t.probesActive() {
			return
		}
		runner.run(t.ctx, deviceID, t.checkStore)
	})
	origins := append([]string{}, cfg.AllowedOrigins...)
	t.allowedOriginsList.Store(&origins)
	t.loadTowerSettings()

	fleetSvc.SetOnChange(func() {
		list, err := fleetSvc.List()
		if err != nil {
			return
		}
		t.fleetEvents.Broadcast(fleet.Event{Type: "devices", Devices: list})
	})

	t.webDir = resolveWebDir(cfg.Master.WebDir)
	t.webFS = webui.FS()
	// The embedded bundle is also the fallback if a disk copy disappears while
	// the master is running.
	if t.webFS != nil {
		if data, err := fs.ReadFile(t.webFS, "index.html"); err == nil {
			t.indexHTML = data
		}
	}
	if t.webDir != "" {
		if data, err := os.ReadFile(filepath.Join(t.webDir, "index.html")); err == nil {
			t.indexHTML = data
		}
	}

	go routine.SafeWrap(t.fleetLoop)
	go routine.SafeWrap(t.maintenanceLoop)
	go routine.SafeWrap(t.reconciler.loop)
	go routine.SafeWrap(t.scheduler.loop)
	go routine.SafeWrap(t.healthRunner.loop)
	t.lifecycle = newLifecycle(t)
	t.deployAPI.lifecycle = t.lifecycle
	go routine.SafeWrap(t.lifecycle.loop)
	t.router = t.routes()
	t.startAgentTransport(cfg)
	t.startLocalAgent(cfg, version)
	logger.Info("Control tower initialized (db=%s, web=%s)", cfg.MasterDBPath(), displayPath(t.webSource()))
	return t, nil
}

// Router returns the master HTTP handler.
func (t *Tower) Router() http.Handler {
	return t.router
}

// JoinToken returns the token agents use to enroll.
func (t *Tower) JoinToken() string {
	return t.fleetSvc.JoinToken()
}

// Close releases master resources.
func (t *Tower) Close() error {
	if t.cancel != nil {
		t.cancel()
	}
	close(t.stop)
	<-t.done
	if t.localAgentProcess != nil {
		t.localAgentProcess.stop()
	}
	if t.agentGRPCServer != nil {
		// Agent streams never end on their own, so GracefulStop alone would
		// wait forever. Hang them up first and force the stop if that stalls.
		t.agentService.Close()
		stopped := make(chan struct{})
		go routine.SafeWrap(func() {
			// Always release the shutdown wait, even on a panic.
			defer close(stopped)
			t.agentGRPCServer.GracefulStop()
		})
		select {
		case <-stopped:
		case <-time.After(agentShutdownWait):
			t.agentGRPCServer.Stop()
		}
	}
	t.listenersMu.Lock()
	for _, listener := range t.listeners {
		_ = listener.Close()
	}
	t.listenersMu.Unlock()
	if t.agentSocketPath != "" {
		_ = os.Remove(t.agentSocketPath)
	}
	t.fleetSvc.SaveLastSeen()
	t.closeLogStore()
	return t.db.Close()
}

// fleetLoop keeps online/offline status fresh for dashboards. Heartbeats also
// trigger broadcasts, but a quiet or dead agent would otherwise leave the
// fleet showing a stale status indefinitely.
