// Package agent implements gloski-agent, the device-side half of the gRPC
// stream: registration, heartbeats, jobs, files and terminal sessions.
package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/peertransfer"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	maxReconnectBackoff = 30 * time.Second
	// A session that lasted this long was healthy, so the next reconnect
	// starts from the shortest delay again.
	stableSession = time.Minute
	// A master that accepts a connection but never answers registration must
	// not hold the agent in a goroutine forever.
	registrationTimeout = 10 * time.Second
	dialTimeout         = 10 * time.Second
	// shutdownGrace is how long an agent told to stop waits for the master to
	// read its last messages before it stops anyway.
	shutdownGrace = 2 * time.Second
)

// nextReconnectBackoff doubles the delay without overshooting the cap.
func nextReconnectBackoff(current time.Duration) time.Duration {
	if current <= 0 {
		return time.Second
	}
	current *= 2
	if current > maxReconnectBackoff {
		return maxReconnectBackoff
	}
	return current
}

var errDisconnected = errors.New("not connected to master")

// Run starts a device agent. It keeps nothing on disk and reconnects to the
// master whenever the stream drops; jobs keep running across reconnects. If the
// master stays unreachable for longer than the grace period, Run stops every
// job and terminal and returns an error saying so.
func Run(cfg *config.Config, version string) error {
	if cfg.Agent.MasterURL == "" {
		return fmt.Errorf("agent.master_url is required (set GLOSKI_AGENT_MASTER_URL)")
	}
	if cfg.Mode != config.ModeAgent {
		return fmt.Errorf("gloski-agent must run in agent mode (current mode: %s)", cfg.Mode)
	}
	if strings.TrimSpace(cfg.Agent.JoinToken) == "" {
		return fmt.Errorf("agent.join_token is required (set GLOSKI_AGENT_JOIN_TOKEN)")
	}

	name := strings.TrimSpace(cfg.Agent.Name)
	if name == "" {
		name, _ = os.Hostname()
	}
	if name == "" {
		name = "gloski-agent"
	}

	// One context ends the agent, whether from a signal or a Shutdown command
	// from the master. A context cannot be "used up" the way a signal read
	// from a channel can, so every loop below sees the stop.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, shutdown := context.WithCancel(ctx)
	defer shutdown()

	// Everything the agent logs from here on is also queued for the master.
	logs := &logBuffer{}
	logger.SetSink(logs)

	rt := &Runtime{
		logs:      logs,
		cfg:       cfg,
		version:   version,
		name:      name,
		machineID: machineID(),
		buildHash: buildHash(),
		stats:     system.NewService(system.NewCollector()),
		files:     files.NewService(cfg),
		peers:     peertransfer.NewServer(),
		shutdown:  shutdown,
		jobs:      make(map[string]*job),
		terminals: make(map[string]*PTYSession),
	}
	return rt.run(ctx)
}

// run is the connection loop. The grace clock starts now, so an agent that
// never reaches the master exits too. Every way out goes through
// stopEverything: nothing the agent started outlives it.
func (rt *Runtime) run(ctx context.Context) (err error) {
	rt.masterLost()
	watchCtx, stopWatch := context.WithCancel(ctx)
	go rt.watchMaster(watchCtx)
	defer func() {
		stopWatch()
		rt.stopEverything()
		if rt.uninstall.Load() {
			logger.CloseOutputFile()
			removeInstall()
			return
		}
		if err == nil && rt.graceExpired.Load() {
			err = fmt.Errorf("master unreachable for longer than %s: stopped all jobs and terminals", rt.currentMasterGrace())
		}
	}()

	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		if err := rt.connectOnce(ctx); err != nil && ctx.Err() == nil {
			if status.Code(err) == codes.FailedPrecondition {
				// The master will not work with this build. Retrying cannot
				// help; exit and let the master install its own build.
				return fmt.Errorf("master refused this agent: %w", err)
			}
			logger.Warn("Agent session ended: %v", err)
		}
		if ctx.Err() != nil {
			break
		}
		if time.Since(started) >= stableSession {
			backoff = time.Second
		}

		logger.Info("Agent will reconnect in %s", backoff)
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		backoff = nextReconnectBackoff(backoff)
	}
	logger.Info("Agent stopped")
	return nil
}

// Runtime is the device-side executor. It lives for the whole agent process;
// the stream to the master comes and goes underneath it.
type Runtime struct {
	cfg       *config.Config
	version   string
	name      string
	machineID string
	buildHash string
	stats     *system.Service
	files     *files.Service
	peers     *peertransfer.Server // listeners for direct copies between devices
	deviceID  string
	shutdown  context.CancelFunc // stops the whole agent

	// masterGrace (a time.Duration) is how long the master may be unreachable
	// before the agent stops everything and exits; lostSince is when it was
	// last lost (zero while connected).
	masterGrace  atomic.Int64
	graceExpired atomic.Bool
	lostMu       sync.Mutex
	lostSince    time.Time
	lostCh       chan struct{} // signalled when the grace clock starts

	// sendMu serializes sends (gRPC streams do not allow concurrent SendMsg)
	// and guards stream, which is nil while disconnected.
	sendMu sync.Mutex
	stream agentv1.Agent_ConnectClient

	mu          sync.Mutex
	jobs        map[string]*job
	terminals   map[string]*PTYSession
	statsRateCh chan int
	logs        *logBuffer // nil in tests that do not ship logs
	uninstall   atomic.Bool
	stopping    atomic.Bool // a Shutdown from the master is being obeyed

	// The master-transfer HTTP client is built once (sync.Once) and shared:
	// folder copies are many small transfers to the same master, and a fresh
	// transport per file paid a dial per file. See transferClient.
	transferOnce sync.Once
	transferHTTP *http.Client
	transferBase string
	transferErr  error

	// checkSem bounds concurrent native/shell probes: the master normally
	// sends a few, but a batch tick must not fork-bomb a Pi.
	checkOnce sync.Once
	checkSem  chan struct{}
}
