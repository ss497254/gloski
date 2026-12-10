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
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/logstore"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/metrics"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/scripts"
	"github.com/ss497254/gloski/internal/tailnet"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

// Tower owns the control tower state, HTTP API, and agent connections.
type Tower struct {
	cfg           *config.Config
	db            *database.Database
	registry      *fleet.Registry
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

	// Maintenance outcome for the self-test. Two mutexes on purpose:
	// maintenanceRunMu serializes whole pruneJobs runs (one at a time, held
	// for the full pass including the backup), while maintenanceMu guards
	// just the last-run record so a self-test read never waits behind a run.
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

// newAgentGRPCServer builds the agent-facing gRPC server: generous message
// sizes for file transfers, and keepalives so a vanished agent is noticed
// without waiting on TCP timeouts (agents ping every 20 seconds).
func newAgentGRPCServer(agentService *agentstream.Service) *grpc.Server {
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(32<<20),
		grpc.MaxSendMsgSize(32<<20),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 10 * time.Second, PermitWithoutStream: true}),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 20 * time.Second, Timeout: 10 * time.Second}),
	)
	agentv1.RegisterAgentServer(server, agentService)
	return server
}

// New opens the database and wires the HTTP API, gRPC listeners, and local agent.
func New(cfg *config.Config, version string) (*Tower, error) {
	db, err := database.Open(cfg.MasterDBPath())
	if err != nil {
		return nil, fmt.Errorf("failed to open master database: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	// fail unwinds a half-built tower: stop the context and close the
	// database, in that order, whichever construction step failed.
	fail := func(err error) (*Tower, error) {
		cancel()
		db.Close()
		return nil, err
	}

	registry, err := fleet.NewRegistry(db, cfg.Master, version, cfg.DataDir)
	if err != nil {
		return fail(fmt.Errorf("failed to initialize device registry: %w", err))
	}

	authSvc, err := auth.NewService(cfg)
	if err != nil {
		return fail(fmt.Errorf("failed to initialize auth service: %w", err))
	}

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "gloski-tower"
	}

	metricStore := metrics.NewStore()
	agentService, err := agentstream.New(db, registry, metricStore, version, cfg.Master.HeartbeatInterval, filepath.Join(cfg.DataDir, "job-logs"))
	if err != nil {
		return fail(fmt.Errorf("failed to initialize agent service: %w", err))
	}

	registry.SetOnline(agentService.Connected)
	grpcServer := newAgentGRPCServer(agentService)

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
		registry:        registry,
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
	dispatchLocks, broadcastScript := t.wireScriptBroadcasts()
	t.wireAgentHooks(agentService)
	t.buildHandlers(cfg, agentService, dist, agentBinary, dispatchLocks, broadcastScript)
	t.applyStartupSettings(cfg, agentService)
	t.loadWebAssets(cfg)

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
	return t.registry.JoinToken()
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
	t.registry.SaveLastSeen()
	t.closeLogStore()
	return t.db.Close()
}

// fleetLoop keeps online/offline status fresh for dashboards. Heartbeats also
// trigger broadcasts, but a quiet or dead agent would otherwise leave the
// fleet showing a stale status indefinitely.

// resolveAgentBinary finds a standalone agent binary beside the master:
// the configured path first, then beside the executable, then the
// usual relative bin/ locations for a development checkout.
func resolveAgentBinary(configured string) string {
	candidates := []string{configured}
	if executable, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(executable), "gloski-agent"))
	}
	candidates = append(candidates,
		filepath.Join("bin", "gloski-agent"),
		filepath.Join("..", "bin", "gloski-agent"),
		filepath.Join("..", "..", "bin", "gloski-agent"),
	)

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return configured
}
