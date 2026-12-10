package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

// One master session: dial, register, then serve commands until the
// stream ends. The reconnect loop and Runtime itself live in run.go;
// the command handlers are in the agent_*.go files.

func (rt *Runtime) connectOnce(ctx context.Context) error {
	logger.Info("Agent connecting to master at %s", rt.cfg.Agent.MasterURL)
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	conn, err := dialMaster(dialCtx, rt.cfg.Agent.MasterURL)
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
	stats, _ := rt.stats.GetStats()
	statsJSON, _ := json.Marshal(stats)

	// Registration goes out directly: the stream is not attached yet, so no
	// job output can slip in ahead of it.
	requestID := strconv.FormatInt(time.Now().UnixNano(), 36)
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: requestID,
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: rt.cfg.Agent.JoinToken,
				Name:      rt.name,
				Hostname:  hostname,
				Platform:  runtime.GOOS + "/" + runtime.GOARCH,
				Version:   rt.version,
				DeployId:  rt.cfg.Agent.DeployID,
				Master:    rt.cfg.Agent.Master,
				StatsJson: string(statsJSON),
				Jobs:      rt.jobStates(),
				MachineId: rt.machineID,
				Arch:      runtime.GOARCH,
				BuildHash: rt.buildHash,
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
	rt.deviceID = registration.GetDeviceId()
	rt.setMasterGrace(registration.GetMasterGraceSec())
	interval := int(registration.GetHeartbeatInterval())
	if interval <= 0 {
		interval = rt.cfg.Agent.HeartbeatInterval
	}
	if interval <= 0 {
		interval = 10
	}
	logger.Info("Agent %s (%s) registered with master", rt.name, rt.deviceID)

	// Order matters: rewind each job to what the master has, then attach the
	// stream, then replay. Attaching first would let live output go out with
	// a stale position and be mistaken for a gap.
	rt.resumeJobs(registration.GetJobs())
	rt.masterReached()
	rt.attach(stream)
	defer func() {
		rt.detach()
		rt.masterLost()
	}()
	rt.flushJobs()

	statsRateCh := make(chan int, 1)
	rt.mu.Lock()
	rt.statsRateCh = statsRateCh
	rt.mu.Unlock()

	sessionDone := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(sessionDone) }) }
	go rt.heartbeatLoop(sessionDone, interval, statsRateCh, finish)
	go rt.receiveLoop(stream, sessionDone, finish)
	go rt.shipLogs(sessionDone)

	select {
	case <-ctx.Done():
		return nil
	case <-sessionDone:
		if rt.stopping.Load() {
			// Shutting down on the master's request: do not report a lost
			// session and reconnect, just wait for the stop.
			<-ctx.Done()
			return nil
		}
		return errors.New("master stream closed")
	}
}

func (rt *Runtime) attach(stream agentv1.Agent_ConnectClient) {
	rt.sendMu.Lock()
	rt.stream = stream
	rt.sendMu.Unlock()
}

// detach drops the stream. Jobs and terminals carry on until the grace period
// runs out.
func (rt *Runtime) detach() {
	rt.sendMu.Lock()
	stream := rt.stream
	rt.stream = nil
	rt.sendMu.Unlock()
	if stream != nil {
		_ = stream.CloseSend()
	}

	// Terminal PTYs are deliberately left running. Output goes into their
	// replay buffer while the stream is down and is sent when a viewer returns.
}

func (rt *Runtime) send(message *agentv1.AgentMessage) error {
	rt.sendMu.Lock()
	defer rt.sendMu.Unlock()
	if rt.stream == nil {
		return errDisconnected
	}
	return rt.stream.Send(message)
}

// sendHeartbeat keeps the stream alive even when stats are momentarily
// unavailable: the next tick sends a fresh sample, so a failed read is not a
// reason to disconnect.
func (rt *Runtime) sendHeartbeat() error {
	stats, err := rt.stats.GetStats()
	if err != nil {
		return nil
	}
	raw, err := json.Marshal(stats)
	if err != nil {
		return nil
	}
	return rt.send(&agentv1.AgentMessage{
		Payload: &agentv1.AgentMessage_Heartbeat{
			Heartbeat: &agentv1.Heartbeat{StatsJson: string(raw)},
		},
	})
}

// setStatsStreamInterval replaces the pending interval instead of blocking
// the command loop. The channel holds one value: if a previous update has not
// been read yet, drop it so the newest cadence wins.
func (rt *Runtime) setStatsStreamInterval(sec int) {
	rt.mu.Lock()
	ch := rt.statsRateCh
	rt.mu.Unlock()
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

func (rt *Runtime) heartbeatLoop(done <-chan struct{}, baseInterval int, statsRateCh <-chan int, finish func()) {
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
					if err := rt.sendHeartbeat(); err != nil {
						return
					}
				}
			}
		case <-ticker.C:
			if err := rt.sendHeartbeat(); err != nil {
				return
			}
		}
	}
}

func (rt *Runtime) receiveLoop(stream agentv1.Agent_ConnectClient, done <-chan struct{}, finish func()) {
	defer finish()
	for {
		message, err := stream.Recv()
		if err != nil {
			if rt.stopping.Load() {
				// The master read everything we sent before closing: stop now.
				rt.shutdown()
				return
			}
			select {
			case <-done:
			default:
				logger.Warn("Agent stream closed: %v", err)
			}
			return
		}
		rt.handle(message)
	}
}

func (rt *Runtime) handle(message *agentv1.MasterMessage) {
	ctx := commandContext(message)
	switch payload := message.Payload.(type) {
	case *agentv1.MasterMessage_RunJob:
		rt.startJob(ctx, message.RequestId, payload.RunJob)
	case *agentv1.MasterMessage_Cancel:
		rt.cancelJob(message.RequestId)
	case *agentv1.MasterMessage_JobAck:
		rt.forgetJob(message.RequestId)
	case *agentv1.MasterMessage_FileRequest:
		go rt.handleFile(ctx, message.RequestId, payload.FileRequest)
	case *agentv1.MasterMessage_FileTransfer:
		go rt.handleTransfer(ctx, message.RequestId, payload.FileTransfer)
	case *agentv1.MasterMessage_ServeTransfer:
		go rt.handleServeTransfer(ctx, message.RequestId, payload.ServeTransfer)
	case *agentv1.MasterMessage_PullTransfer:
		go rt.handlePullTransfer(ctx, message.RequestId, payload.PullTransfer)
	case *agentv1.MasterMessage_ProcessRequest:
		go rt.handleProcesses(message.RequestId, payload.ProcessRequest)
	case *agentv1.MasterMessage_HostTool:
		go rt.handleHostTool(ctx, message.RequestId, payload.HostTool)
	case *agentv1.MasterMessage_CheckRequest:
		go rt.handleCheck(message.RequestId, payload.CheckRequest)
	case *agentv1.MasterMessage_TerminalOpen:
		rt.openTerminal(message.RequestId, payload.TerminalOpen)
	case *agentv1.MasterMessage_TerminalInput:
		rt.terminalInput(message.RequestId, payload.TerminalInput.GetData())
	case *agentv1.MasterMessage_TerminalResize:
		rt.resizeTerminal(message.RequestId, payload.TerminalResize.GetCols(), payload.TerminalResize.GetRows())
	case *agentv1.MasterMessage_TerminalList:
		go rt.handleTerminalList(message.RequestId)
	case *agentv1.MasterMessage_TerminalClose:
		rt.closeTerminal(message.RequestId)
	case *agentv1.MasterMessage_PolicyUpdate:
		rt.setMasterGrace(payload.PolicyUpdate.GetMasterGraceSec())
	case *agentv1.MasterMessage_StatsStream:
		rt.setStatsStreamInterval(int(payload.StatsStream.GetIntervalSec()))
	case *agentv1.MasterMessage_Shutdown:
		// Cancel rather than exit so running jobs and terminals are cleaned up.
		logger.Info("Master requested agent shutdown (uninstall=%v)", payload.Shutdown.GetUninstall())
		if payload.Shutdown.GetUninstall() {
			rt.uninstall.Store(true)
		}
		// Cancelling resets the stream at once and drops whatever is still
		// queued on it, including the log lines that say why the agent
		// stopped. So send them, close our side of the stream, and stop when
		// the master has read it to the end (receiveLoop) or after a short
		// wait if the master never answers.
		rt.stopping.Store(true)
		rt.flushLogs()
		rt.detach()
		time.AfterFunc(shutdownGrace, rt.shutdown)
	}
}
