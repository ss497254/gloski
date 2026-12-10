package agentstream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/metrics"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The Connect stream lifecycle: registration validation and enrollment,
// publishing the connection, and dispatching incoming agent messages
// until the stream ends. Job reconciliation on (re)connect is in
// reconcile.go; the pending-request plumbing is in requests.go.

// reject refuses a registration: it logs why, remembers the reason so
// "offline" can be explained later, and answers with the gRPC code.
func (svc *Service) reject(name, reason string, code codes.Code, message string) error {
	logger.Warn("Rejected agent %q: %s", name, reason)
	svc.noteRejection(name, reason)
	return status.Error(code, message)
}

// validateRegistration checks the parts of a registration that can be refused
// before any device state changes: the protocol version, and a second
// machine claiming a live device's name.
func (svc *Service) validateRegistration(registration *agentv1.RegisterRequest) error {
	if registration.GetProtocol() != agentv1.ProtocolVersion {
		return svc.reject(registration.GetName(), "agent build is incompatible with this master", codes.FailedPrecondition, "incompatible agent build")
	}
	// Devices are keyed by name. A second machine using a name that is live
	// right now would otherwise take over the first one's identity and jobs,
	// and the two would then evict each other forever.
	if id, machine, found := svc.registry.Identity(registration.GetName()); found && svc.Connected(id) &&
		machine != "" && registration.GetMachineId() != "" && machine != registration.GetMachineId() {
		reason := "another machine is already connected with this name"
		return svc.reject(registration.GetName(), reason, codes.AlreadyExists, reason)
	}
	return nil
}

// register enrolls (or refreshes) the device for a validated registration
// and returns it with its device token. lastSeen is when the device was last
// heard from before this registration; reconcileJobs uses it to explain jobs
// the agent no longer holds.
func (svc *Service) register(registration *agentv1.RegisterRequest) (device *fleet.Device, token string, lastSeen time.Time, err error) {
	if id, _, found := svc.registry.Identity(registration.GetName()); found {
		if previous, err := svc.registry.Get(id); err == nil {
			lastSeen = previous.LastSeen
		}
	}
	stats := decodeStats(registration.GetStatsJson())
	registered, err := svc.registry.Register(fleet.RegisterRequest{
		JoinToken: registration.GetJoinToken(),
		Name:      registration.GetName(),
		URL:       agentURLLabel,
		Hostname:  registration.GetHostname(),
		Platform:  registration.GetPlatform(),
		Version:   registration.GetVersion(),
		DeployID:  registration.GetDeployId(),
		Master:    registration.GetMaster(),
		MachineID: registration.GetMachineId(),
		Stats:     stats,
	})
	if err != nil {
		// Only a bad token is a token rejection. A database or validation error
		// must say what it was, or Diagnose points at the wrong link.
		if errors.Is(err, fleet.ErrInvalidJoinToken) {
			return nil, "", lastSeen, svc.reject(registration.GetName(), "join token rejected", codes.Unauthenticated, "invalid join token")
		}
		reason := "registration failed: " + err.Error()
		return nil, "", lastSeen, svc.reject(registration.GetName(), reason, codes.Internal, reason)
	}
	device, err = svc.registry.Get(registered.DeviceID)
	if err != nil {
		reason := "failed to load the registered device: " + err.Error()
		return nil, "", lastSeen, svc.reject(registration.GetName(), reason, codes.Internal, reason)
	}
	return device, registered.DeviceToken, lastSeen, nil
}

// publish makes conn the live stream for device, replacing any previous one,
// and clears the offline mark a late teardown of the old stream may have
// written: heartbeats no longer rewrite the device row, so such a mark would
// otherwise survive until the next real disconnect and backdate it. The
// caller registers the disconnect teardown (defer svc.disconnect(conn)).
func (svc *Service) publish(conn *connection, device *fleet.Device, name string) {
	svc.mu.Lock()
	if previous := svc.connections[device.ID]; previous != nil {
		// Hang up the old stream; its teardown must not undo the new connection.
		previous.replaced.Store(true)
		previous.close()
	}
	svc.connections[device.ID] = conn
	delete(svc.rejections, name)
	svc.mu.Unlock()
	_ = svc.registry.ClearOffline(device.ID)
}

// Connect handles one agent stream. A reconnecting agent registers again and
// gets a new token; the old connection is hung up and marked replaced so its
// teardown does not mark the device offline. Jobs are not tied to a stream:
// registration reconciles what the agent still holds with what the master
// is waiting on.
func (svc *Service) Connect(stream agentv1.Agent_ConnectServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	registration := first.GetRegister()
	if registration == nil {
		return status.Error(codes.InvalidArgument, "first message must be a registration")
	}
	if err := svc.validateRegistration(registration); err != nil {
		return err
	}
	device, token, lastSeen, err := svc.register(registration)
	if err != nil {
		return err
	}

	conn := &connection{
		deviceID:     device.ID,
		arch:         registration.GetArch(),
		buildHash:    registration.GetBuildHash(),
		stream:       stream,
		closed:       make(chan struct{}),
		disconnected: make(chan struct{}),
		pending:      make(map[string]chan *agentv1.AgentMessage),
		terminals:    make(map[string]*terminalSubscribers),
		replayViews:  make(map[string]*TerminalOutput),
	}
	resumes := svc.reconcileJobs(device.ID, registration.GetJobs(), svc.abandonReason(lastSeen))

	response := &agentv1.MasterMessage{
		RequestId: first.RequestId,
		Payload: &agentv1.MasterMessage_RegisterResponse{
			RegisterResponse: &agentv1.RegisterResponse{
				DeviceId:          device.ID,
				DeviceToken:       token,
				HeartbeatInterval: int32(svc.interval.Load()),
				MasterVersion:     svc.version,
				Jobs:              resumes,
				MasterGraceSec:    int32(svc.masterGraceSec.Load()),
			},
		},
	}
	// Send the response before publishing the stream. A command sent by the
	// scheduler in between would otherwise reach the agent as its first
	// message, before it has seen the registration response, and the agent
	// would drop the session as unknown.
	if err := conn.send(response); err != nil {
		return err
	}

	svc.publish(conn, device, registration.GetName())
	defer svc.disconnect(conn)

	logger.Info("Agent connected over gRPC: %s (%s)", device.Name, device.ID)
	svc.registry.Changed()
	if svc.onConnect != nil {
		go routine.SafeWrap(func() { svc.onConnect(device.ID) })
	}

	svc.serveStream(conn, stream)
	return nil
}

// serveStream dispatches incoming messages until the stream ends or the
// master hangs up. Recv blocks, so it runs on its own goroutine; returning
// from Connect is the only way to end the stream from the master side, and
// doing so also unblocks that goroutine.
func (svc *Service) serveStream(conn *connection, stream agentv1.Agent_ConnectServer) {
	incoming := make(chan *agentv1.AgentMessage)
	receiveErr := make(chan error, 1)
	go routine.SafeWrap(func() {
		failure := errors.New("agent receive loop stopped unexpectedly")
		defer func() {
			if failure != nil {
				select {
				case receiveErr <- failure:
				default:
				}
			}
		}()
		for {
			message, err := stream.Recv()
			if err != nil {
				failure = err
				return
			}
			select {
			case incoming <- message:
			case <-conn.closed:
				failure = nil
				return
			}
		}
	})
	for {
		select {
		case <-conn.closed:
			return
		case err := <-receiveErr:
			if !errors.Is(err, context.Canceled) {
				logger.Debug("Agent stream %s closed: %v", conn.deviceID, err)
			}
			return
		case message := <-incoming:
			svc.handle(conn, message)
		}
	}
}

func (svc *Service) handle(conn *connection, message *agentv1.AgentMessage) {
	switch payload := message.Payload.(type) {
	case *agentv1.AgentMessage_Heartbeat:
		stats := decodeStats(payload.Heartbeat.GetStatsJson())
		if err := svc.registry.Heartbeat(conn.deviceID, stats); err != nil {
			logger.Warn("Heartbeat from %s rejected: %v", conn.deviceID, err)
			break
		}
		svc.recordMetrics(conn.deviceID, stats)
		if stats != nil && svc.onStats != nil {
			svc.onStats(conn.deviceID, stats)
		}
		if svc.onHeartbeat != nil {
			go routine.SafeWrap(func() { svc.onHeartbeat(conn.deviceID) })
		}
	case *agentv1.AgentMessage_JobStarted:
		if err := svc.jobs.SetPID(message.RequestId, int(payload.JobStarted.GetPid())); err != nil {
			logger.Warn("Failed to store PID for job %s: %v", message.RequestId, err)
			break
		}
		svc.emitJobChange(conn.deviceID, message.RequestId)
	case *agentv1.AgentMessage_JobOutput:
		delta, err := svc.jobs.AppendLogDelta(message.RequestId, payload.JobOutput.GetSeq(), payload.JobOutput.GetChunk(), payload.JobOutput.GetStderr())
		if err != nil {
			logger.Warn("Failed to store job output for %s: %v", message.RequestId, err)
			break
		}
		if delta != nil && svc.onJobLog != nil {
			svc.onJobLog(*delta)
		}
	case *agentv1.AgentMessage_JobResult:
		result := payload.JobResult
		svc.stopMu.Lock()
		_, stopped := svc.stopping[message.RequestId]
		delete(svc.stopping, message.RequestId)
		svc.stopMu.Unlock()
		if err := svc.jobs.Finish(message.RequestId, int(result.GetExitCode()), result.GetError(), stopped); err != nil {
			logger.Warn("Failed to finish job %s: %v", message.RequestId, err)
			break // no ack: the agent keeps the result and offers it again
		}
		slog.Info("job result stored", logger.KeyDevice, conn.deviceID, logger.KeyJob, message.RequestId,
			"exit_code", result.GetExitCode(), "error", result.GetError(), "stopped", stopped)
		svc.emitJobChange(conn.deviceID, message.RequestId)
		if svc.onJobFinish != nil {
			go routine.SafeWrap(func() { svc.onJobFinish(message.RequestId) })
		}
		// Tell the agent the result is stored so it can drop the job.
		_ = conn.send(&agentv1.MasterMessage{
			RequestId: message.RequestId,
			Payload:   &agentv1.MasterMessage_JobAck{JobAck: &agentv1.JobAck{}},
		})
	case *agentv1.AgentMessage_FileResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_ProcessResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_CheckResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_HostToolResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_TerminalListResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_ServeTransferReply:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_PullTransferResult:
		conn.respond(message.RequestId, message)
	case *agentv1.AgentMessage_TransferProgress:
		// Progress has its own channel so a dropped update can never crowd
		// out the final result.
		conn.respond(message.RequestId+progressSuffix, message)
	case *agentv1.AgentMessage_TerminalOutput:
		conn.terminalOutput(message.RequestId, payload.TerminalOutput)
	case *agentv1.AgentMessage_LogBatch:
		if svc.onLogs != nil {
			svc.onLogs(conn.deviceID, payload.LogBatch.GetLines())
		}
	}
}

// recordMetrics persists one sample per metric, at most once every
// metrics.SampleInterval. The store is in memory and Record ignores its
// context, so no timeout is needed; the Due pre-check skips building the
// samples at all on heartbeats in between.
func (svc *Service) recordMetrics(deviceID string, stats *system.Stats) {
	if svc.metrics == nil || stats == nil {
		return
	}
	now := time.Now().UTC()
	if !svc.metrics.Due(deviceID, now) {
		return
	}
	if _, err := svc.metrics.Record(context.Background(), deviceID, now, metrics.SamplesFromStats(stats)); err != nil {
		logger.Warn("Failed to record metrics for %s: %v", deviceID, err)
	}
}

func (svc *Service) disconnect(conn *connection) {
	defer close(conn.disconnected)
	svc.mu.Lock()
	if svc.connections[conn.deviceID] == conn {
		delete(svc.connections, conn.deviceID)
	}
	svc.mu.Unlock()

	conn.mu.Lock()
	for id, channel := range conn.pending {
		close(channel)
		delete(conn.pending, id)
	}
	for id, subscribers := range conn.terminals {
		subscribers.close()
		delete(conn.terminals, id)
	}
	for token := range conn.replayViews {
		delete(conn.replayViews, token)
	}
	conn.mu.Unlock()

	if conn.replaced.Load() {
		logger.Info("Agent connection replaced: %s", conn.deviceID)
		return
	}
	// Running jobs are left alone: the agent keeps them going and reports
	// back when it reconnects.
	_ = svc.registry.SetOffline(conn.deviceID, "agent stream disconnected", time.Now().UTC())
	// A new stream may have attached between the check above and this write.
	// It clears the mark after attaching, so whichever of the two writes lands
	// last, a connected device does not stay marked offline.
	svc.mu.RLock()
	reconnected := svc.connections[conn.deviceID] != nil
	svc.mu.RUnlock()
	if reconnected {
		_ = svc.registry.ClearOffline(conn.deviceID)
		return
	}
	logger.Info("Agent disconnected: %s", conn.deviceID)
}

func (svc *Service) connection(deviceID string) (*connection, error) {
	svc.mu.RLock()
	conn := svc.connections[deviceID]
	svc.mu.RUnlock()
	if conn == nil {
		return nil, ErrNoAgent
	}
	return conn, nil
}

func decodeStats(raw string) *system.Stats {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var stats system.Stats
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&stats); err != nil {
		logger.Warn("Failed to decode agent stats: %v", err)
		return nil
	}
	return &stats
}
