// Package master serves the dashboard and browser API and owns the gRPC
// listeners that agents connect to. Fleet state lives in internal/fleet.
package master

import (
	"context"
	"fmt"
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
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/scripts"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/internal/tailnet"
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

	checkStore  *checks.Store
	actionStore *actions.Store
	metricStore *metrics.Store
	logStore    *logstore.Store // nil if logs.db could not be opened
	scriptStore *scripts.Store
	reconciler  *serviceReconciler
	scheduler   *taskScheduler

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

	deployTimeoutSec atomic.Int64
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

	metricStore := metrics.NewStore(db)
	agentService, err := agentstream.New(db, fleetSvc, metricStore, version, cfg.Master.HeartbeatInterval)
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
		checkStore:      checks.NewStore(db),
		actionStore:     actions.NewStore(db),
		metricStore:     metricStore,
		scriptStore:     scripts.NewStore(db),
	}
	t.openLogStore()
	t.reconciler = newServiceReconciler(t.scriptStore, fleetSvc, agentService, t.stop)
	t.scheduler = newTaskScheduler(t.scriptStore, fleetSvc, agentService, t.stop)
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
	t.deviceAPI = &deviceHandlers{
		agentService: agentService,
		fleetSvc:     fleetSvc,
		metricStore:  metricStore,
		transfers:    make(map[string]*transfer),
		touchStats:   t.touchStatsAccess,
	}
	t.deployAPI = &deployHandlers{
		fleetSvc:      fleetSvc,
		installer:     t.installer,
		actionStore:   t.actionStore,
		tailnetClient: t.tailnetClient,
		agentService:  agentService,
		dist:          dist,
		agentBinary:   agentBinary,
		agentGRPCURL:  t.agentGRPCURL,
		ctx:           ctx,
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
		deviceTarget:  t.deviceTarget,
		towerInfo:     t.towerInfoPayload,
		updateConfig:  t.applyTowerSettings,
		runMaint:      t.runMaintenanceNow,
		ctx:           ctx,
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
		agentURL: t.agentGRPCURL,
		ctx:      ctx,
	}

	if cfg.Master.DeployTimeout > 0 {
		t.deployTimeoutSec.Store(int64(cfg.Master.DeployTimeout))
	} else {
		t.deployTimeoutSec.Store(120)
	}
	t.loadTowerSettings()

	definitions := probeDefinitions(cfg.Probes)
	if len(definitions) > 0 {
		runner := newProbeRunner(definitions, t.agentService.Check)
		agentService.SetHeartbeatHook(func(deviceID string) {
			if !t.probesActive() {
				return
			}
			runner.run(t.ctx, deviceID, t.checkStore)
		})
	}
	// A changed probe target gets a new check ID. Drop results for probes that
	// are no longer configured so a device does not show stale health forever.
	activeChecks := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		activeChecks = append(activeChecks, definition.ID())
	}
	if removed, err := t.checkStore.PruneUnknownChecks(ctx, activeChecks, len(definitions) == 0); err != nil {
		logger.Warn("Could not prune results for removed probes: %v", err)
	} else if removed > 0 {
		logger.Info("Removed %d results for probes that are no longer configured", removed)
	}

	fleetSvc.SetOnChange(func() {
		list, err := fleetSvc.List()
		if err != nil {
			return
		}
		t.fleetEvents.Broadcast(fleet.Event{Type: "devices", Devices: list})
	})

	t.webDir = resolveWebDir(cfg.Master.WebDir)
	if t.webDir != "" {
		if data, err := os.ReadFile(filepath.Join(t.webDir, "index.html")); err == nil {
			t.indexHTML = data
		}
	}

	go routine.SafeWrap(t.fleetLoop)
	go routine.SafeWrap(t.maintenanceLoop)
	go routine.SafeWrap(t.reconciler.loop)
	go routine.SafeWrap(t.scheduler.loop)
	t.lifecycle = newLifecycle(t)
	t.deployAPI.lifecycle = t.lifecycle
	go routine.SafeWrap(t.lifecycle.loop)
	t.router = t.routes()
	t.startAgentTransport(cfg)
	t.startLocalAgent(cfg, version)
	logger.Info("Control tower initialized (db=%s, web=%s)", cfg.MasterDBPath(), displayPath(t.webDir))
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
	t.closeLogStore()
	return t.db.Close()
}

// fleetLoop keeps online/offline status fresh for dashboards. Heartbeats also
// trigger broadcasts, but a quiet or dead agent would otherwise leave the
// fleet showing a stale status indefinitely.
