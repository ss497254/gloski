// Package agent implements gloski-agent, the device-side half of the gRPC
// stream: registration, heartbeats, jobs, files and terminal sessions.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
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

	worker := &Runtime{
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
		terms:     make(map[string]*PTYSession),
	}
	return worker.run(ctx)
}

// run is the connection loop. The grace clock starts now, so an agent that
// never reaches the master exits too. Every way out goes through
// stopEverything: nothing the agent started outlives it.
func (w *Runtime) run(ctx context.Context) (err error) {
	w.masterLost()
	watchCtx, stopWatch := context.WithCancel(ctx)
	go w.watchMaster(watchCtx)
	defer func() {
		stopWatch()
		w.stopEverything()
		if w.uninstall.Load() {
			logger.CloseOutputFile()
			removeInstall()
			return
		}
		if err == nil && w.graceExpired.Load() {
			err = fmt.Errorf("master unreachable for longer than %s: stopped all jobs and terminals", w.currentMasterGrace())
		}
	}()

	backoff := time.Second
	for ctx.Err() == nil {
		started := time.Now()
		if err := w.connectOnce(ctx); err != nil && ctx.Err() == nil {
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

	// sendMu serializes sends (gRPC streams do not allow concurrent SendMsg)
	// and guards stream, which is nil while disconnected.
	sendMu sync.Mutex
	stream agentv1.Agent_ConnectClient

	mu          sync.Mutex
	jobs        map[string]*job
	terms       map[string]*PTYSession
	statsRateCh chan int
	logs        *logBuffer // nil in tests that do not ship logs
	uninstall   atomic.Bool
	stopping    atomic.Bool // a Shutdown from the master is being obeyed
}

func (w *Runtime) connectOnce(ctx context.Context) error {
	logger.Info("Agent connecting to master at %s", w.cfg.Agent.MasterURL)
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	conn, err := dialMaster(dialCtx, w.cfg.Agent.MasterURL)
	cancel()
	if err != nil {
		return fmt.Errorf("failed to connect to master: %w", err)
	}
	defer conn.Close()

	// The stream gets its own context so leaving this function always ends it.
	streamCtx, endStream := context.WithCancel(ctx)
	defer endStream()
	// A connection that never answers registration must not pin this goroutine.
	var regMu sync.Mutex
	registered := false
	regTimer := time.AfterFunc(registrationTimeout, func() {
		regMu.Lock()
		defer regMu.Unlock()
		if !registered {
			endStream()
		}
	})
	defer regTimer.Stop()
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		return fmt.Errorf("failed to open agent stream: %w", err)
	}

	hostname, _ := os.Hostname()
	stats, _ := w.stats.GetStats()
	statsJSON, _ := json.Marshal(stats)

	// Registration goes out directly: the stream is not attached yet, so no
	// job output can slip in ahead of it.
	requestID := strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: requestID,
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: w.cfg.Agent.JoinToken,
				Name:      w.name,
				Hostname:  hostname,
				Platform:  runtime.GOOS + "/" + runtime.GOARCH,
				Version:   w.version,
				DeployId:  w.cfg.Agent.DeployID,
				Master:    w.cfg.Agent.Master,
				StatsJson: string(statsJSON),
				Jobs:      w.jobStates(),
				MachineId: w.machineID,
				Arch:      runtime.GOARCH,
				BuildHash: w.buildHash,
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		return fmt.Errorf("failed to register: %w", err)
	}

	response, err := stream.Recv()
	regMu.Lock()
	registered = true
	regTimer.Stop()
	regMu.Unlock()
	if err != nil {
		return fmt.Errorf("registration failed: %w", err)
	}
	registration := response.GetRegisterResponse()
	if registration == nil {
		return errors.New("master did not return a registration response")
	}
	w.deviceID = registration.GetDeviceId()
	w.setMasterGrace(registration.GetMasterGraceSec())
	interval := int(registration.GetHeartbeatInterval())
	if interval <= 0 {
		interval = w.cfg.Agent.HeartbeatInterval
	}
	if interval <= 0 {
		interval = 10
	}
	logger.Info("Agent %s (%s) registered with master", w.name, w.deviceID)

	// Order matters: rewind each job to what the master has, then attach the
	// stream, then replay. Attaching first would let live output go out with
	// a stale position and be mistaken for a gap.
	w.resumeJobs(registration.GetJobs())
	w.masterReached()
	w.attach(stream)
	defer func() {
		w.detach()
		w.masterLost()
	}()
	w.flushJobs()

	statsRateCh := make(chan int, 1)
	w.mu.Lock()
	w.statsRateCh = statsRateCh
	w.mu.Unlock()

	sessionDone := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(sessionDone) }) }
	go w.heartbeatLoop(sessionDone, interval, statsRateCh, finish)
	go w.receiveLoop(stream, sessionDone, finish)
	go w.shipLogs(sessionDone)

	select {
	case <-ctx.Done():
		return nil
	case <-sessionDone:
		if w.stopping.Load() {
			// Shutting down on the master's request: do not report a lost
			// session and reconnect, just wait for the stop.
			<-ctx.Done()
			return nil
		}
		return errors.New("master stream closed")
	}
}

func (w *Runtime) attach(stream agentv1.Agent_ConnectClient) {
	w.sendMu.Lock()
	w.stream = stream
	w.sendMu.Unlock()
}

// detach drops the stream. Jobs and terminals carry on until the grace period
// runs out.
func (w *Runtime) detach() {
	w.sendMu.Lock()
	stream := w.stream
	w.stream = nil
	w.sendMu.Unlock()
	if stream != nil {
		_ = stream.CloseSend()
	}

	// Terminal PTYs are deliberately left running. Output goes into their
	// replay buffer while the stream is down and is sent when a viewer returns.
}

func (w *Runtime) send(message *agentv1.AgentMessage) error {
	w.sendMu.Lock()
	defer w.sendMu.Unlock()
	if w.stream == nil {
		return errDisconnected
	}
	return w.stream.Send(message)
}

// sendHeartbeat keeps the stream alive even when stats are momentarily
// unavailable: the next tick sends a fresh sample, so a failed read is not a
// reason to disconnect.
func (w *Runtime) sendHeartbeat() error {
	stats, err := w.stats.GetStats()
	if err != nil {
		return nil
	}
	raw, err := json.Marshal(stats)
	if err != nil {
		return nil
	}
	return w.send(&agentv1.AgentMessage{
		Payload: &agentv1.AgentMessage_Heartbeat{
			Heartbeat: &agentv1.Heartbeat{StatsJson: string(raw)},
		},
	})
}

// setStatsStreamInterval replaces the pending interval instead of blocking
// the command loop. The channel holds one value: if a previous update has not
// been read yet, drop it so the newest cadence wins.
func (w *Runtime) setStatsStreamInterval(sec int) {
	w.mu.Lock()
	ch := w.statsRateCh
	w.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- sec:
	default:
		select {
		case <-ch:
		default:
		}
		select {
		case ch <- sec:
		default:
		}
	}
}

func (w *Runtime) heartbeatLoop(done <-chan struct{}, baseInterval int, statsRateCh <-chan int, finish func()) {
	defer finish()
	activeSec := baseInterval
	ticker := time.NewTicker(time.Duration(activeSec) * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case liveSec := <-statsRateCh:
			nextSec := baseInterval
			if liveSec > 0 {
				nextSec = liveSec
			}
			if nextSec != activeSec {
				wasSlow := activeSec > nextSec
				activeSec = nextSec
				ticker.Reset(time.Duration(activeSec) * time.Second)
				if wasSlow {
					if err := w.sendHeartbeat(); err != nil {
						return
					}
				}
			}
		case <-ticker.C:
			if err := w.sendHeartbeat(); err != nil {
				return
			}
		}
	}
}

func (w *Runtime) receiveLoop(stream agentv1.Agent_ConnectClient, done <-chan struct{}, finish func()) {
	defer finish()
	for {
		message, err := stream.Recv()
		if err != nil {
			if w.stopping.Load() {
				// The master read everything we sent before closing: stop now.
				w.shutdown()
				return
			}
			select {
			case <-done:
			default:
				logger.Warn("Agent stream closed: %v", err)
			}
			return
		}
		w.handle(message)
	}
}

func (w *Runtime) handle(message *agentv1.MasterMessage) {
	ctx := commandContext(message)
	switch payload := message.Payload.(type) {
	case *agentv1.MasterMessage_RunJob:
		w.startJob(ctx, message.RequestId, payload.RunJob)
	case *agentv1.MasterMessage_Cancel:
		w.cancelJob(message.RequestId)
	case *agentv1.MasterMessage_JobAck:
		w.forgetJob(message.RequestId)
	case *agentv1.MasterMessage_FileRequest:
		go w.handleFile(ctx, message.RequestId, payload.FileRequest)
	case *agentv1.MasterMessage_FileTransfer:
		go w.handleTransfer(ctx, message.RequestId, payload.FileTransfer)
	case *agentv1.MasterMessage_ServeTransfer:
		go w.handleServeTransfer(ctx, message.RequestId, payload.ServeTransfer)
	case *agentv1.MasterMessage_PullTransfer:
		go w.handlePullTransfer(ctx, message.RequestId, payload.PullTransfer)
	case *agentv1.MasterMessage_ProcessRequest:
		go w.handleProcesses(message.RequestId, payload.ProcessRequest)
	case *agentv1.MasterMessage_HostTool:
		go w.handleHostTool(ctx, message.RequestId, payload.HostTool)
	case *agentv1.MasterMessage_CheckRequest:
		go w.handleCheck(message.RequestId, payload.CheckRequest)
	case *agentv1.MasterMessage_TerminalOpen:
		w.openTerminal(message.RequestId, payload.TerminalOpen)
	case *agentv1.MasterMessage_TerminalInput:
		w.terminalInput(message.RequestId, payload.TerminalInput.GetData())
	case *agentv1.MasterMessage_TerminalResize:
		w.resizeTerminal(message.RequestId, payload.TerminalResize.GetCols(), payload.TerminalResize.GetRows())
	case *agentv1.MasterMessage_TerminalList:
		go w.handleTerminalList(message.RequestId)
	case *agentv1.MasterMessage_TerminalClose:
		w.closeTerminal(message.RequestId)
	case *agentv1.MasterMessage_PolicyUpdate:
		w.setMasterGrace(payload.PolicyUpdate.GetMasterGraceSec())
	case *agentv1.MasterMessage_StatsStream:
		w.setStatsStreamInterval(int(payload.StatsStream.GetIntervalSec()))
	case *agentv1.MasterMessage_Shutdown:
		// Cancel rather than exit so running jobs and terminals are cleaned up.
		logger.Info("Master requested agent shutdown (uninstall=%v)", payload.Shutdown.GetUninstall())
		if payload.Shutdown.GetUninstall() {
			w.uninstall.Store(true)
		}
		// Cancelling resets the stream at once and drops whatever is still
		// queued on it, including the log lines that say why the agent
		// stopped. So send them, close our side of the stream, and stop when
		// the master has read it to the end (receiveLoop) or after a short
		// wait if the master never answers.
		w.stopping.Store(true)
		w.flushLogs()
		w.detach()
		time.AfterFunc(shutdownGrace, w.shutdown)
	}
}
