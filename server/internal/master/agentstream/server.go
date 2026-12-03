// Package agentstream implements the master side of the bidirectional gRPC
// stream used by every device, including the master's own agent.
package agentstream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/metrics"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// DefaultMasterGrace is how long an agent may go without the master before it
// stops everything it started and exits, unless the owner sets another value.
const DefaultMasterGrace = 5 * time.Minute

const (
	defaultHeartbeatInterval = 10
	agentURLLabel            = "grpc://agent"
	fileRequestTimeout       = 20 * time.Second
	// fileCopyTimeout bounds one copy, move or recursive delete. A large tree takes
	// a while; the browser request stays open for the whole copy.
	fileCopyTimeout        = 2 * time.Hour
	processRequestTimeout  = 10 * time.Second
	hostToolRequestTimeout = 25 * time.Second
)

// checkRequestTimeout is a var so transport tests can shorten the deadline
// without waiting ten seconds for a probe that never answers.
var checkRequestTimeout = 10 * time.Second

// ErrNoAgent means the device has no live agent stream.
var ErrNoAgent = errors.New("agent is not connected")

// RemoteError is a plain error message reported by an agent, safe to show in
// the browser (for example a failed systemctl or docker command).
type RemoteError struct{ Message string }

func (e *RemoteError) Error() string { return e.Message }

// Service owns agent connections and dispatches commands to them.
type Service struct {
	agentv1.UnimplementedAgentServer

	fleetSvc *fleet.Registry
	jobs     *jobs.Store
	metrics  *metrics.Store
	// onHeartbeat, when set, is called off the stream dispatch loop so slow
	// scheduled work cannot delay job or terminal messages.
	onHeartbeat func(deviceID string)
	onConnect   func(deviceID string)
	onJobFinish func(jobID string)
	onJobLog    func(delta jobs.LogDelta)
	onJobChange func(deviceID string, job *jobs.Job, deletedID string)
	onStats     func(deviceID string, stats *system.Stats)
	onLogs      func(deviceID string, lines [][]byte)
	version     string
	// interval is the heartbeat interval in seconds sent in the registration
	// reply; the Settings page can change it for agents that connect later.
	interval atomic.Int64
	// masterGraceSec is sent to agents: past it without the master they stop
	// everything and exit.
	masterGraceSec atomic.Int64

	mu          sync.RWMutex
	connections map[string]*connection
	// rejections maps an agent name to why it was last refused.
	rejections map[string]string

	// stopping holds jobs the user cancelled, so their result is recorded as
	// stopped rather than failed.
	stopMu   sync.Mutex
	stopping map[string]struct{}
}

// New creates the master-side stream service and its job store.
func New(db *database.Database, fleetSvc *fleet.Registry, metricStore *metrics.Store, version string, interval int, jobLogDir string) (*Service, error) {
	jobStore, err := jobs.NewStore(db, jobLogDir)
	if err != nil {
		return nil, err
	}
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}
	svc := &Service{
		fleetSvc:    fleetSvc,
		jobs:        jobStore,
		metrics:     metricStore,
		version:     version,
		connections: make(map[string]*connection),
		stopping:    make(map[string]struct{}),
	}
	svc.interval.Store(int64(interval))
	svc.masterGraceSec.Store(int64(DefaultMasterGrace / time.Second))
	return svc, nil
}

// SetHeartbeatHook installs work that should run after a heartbeat is stored.
// It is called in its own goroutine so the stream dispatch loop never waits on
// it.
func (svc *Service) SetHeartbeatHook(fn func(deviceID string)) {
	svc.onHeartbeat = fn
}

// SetLifecycleHooks installs callbacks invoked when an agent connects or a job
// finishes so the service reconciler can react immediately.
func (svc *Service) SetLifecycleHooks(onConnect, onJobFinish func(id string)) {
	svc.onConnect = onConnect
	svc.onJobFinish = onJobFinish
}

// SetLogHook installs the receiver for log lines sent by agents.
func (svc *Service) SetLogHook(fn func(deviceID string, lines [][]byte)) {
	svc.onLogs = fn
}

// SetEventHooks installs callbacks invoked for real-time WebSocket broadcasts
// (live log deltas, job state updates, and device stats updates).
func (svc *Service) SetEventHooks(
	onJobLog func(delta jobs.LogDelta),
	onJobChange func(deviceID string, job *jobs.Job, deletedID string),
	onStats func(deviceID string, stats *system.Stats),
) {
	svc.onJobLog = onJobLog
	svc.onJobChange = onJobChange
	svc.onStats = onStats
}

func (svc *Service) emitJobChange(deviceID, jobID string) {
	if svc.onJobChange == nil {
		return
	}
	job, err := svc.jobs.Get(jobID)
	if err != nil {
		return
	}
	svc.onJobChange(deviceID, job, "")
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
	if registration.GetProtocol() != agentv1.ProtocolVersion {
		logger.Warn("Rejected agent %q: it speaks protocol %d, this master speaks %d", registration.GetName(), registration.GetProtocol(), agentv1.ProtocolVersion)
		svc.noteRejection(registration.GetName(), "agent build is incompatible with this master")
		return status.Error(codes.FailedPrecondition, "incompatible agent build")
	}

	// Devices are keyed by name. A second machine using a name that is live
	// right now would otherwise take over the first one's identity and jobs,
	// and the two would then evict each other forever.
	if id, machine, found := svc.fleetSvc.Identity(registration.GetName()); found && svc.Connected(id) &&
		machine != "" && registration.GetMachineId() != "" && machine != registration.GetMachineId() {
		reason := "another machine is already connected with this name"
		logger.Warn("Rejected agent %q: %s", registration.GetName(), reason)
		svc.noteRejection(registration.GetName(), reason)
		return status.Error(codes.AlreadyExists, reason)
	}

	// When this device was last heard from, read before registering updates it.
	// It explains jobs the agent no longer holds.
	var lastSeen time.Time
	if id, _, found := svc.fleetSvc.Identity(registration.GetName()); found {
		if previous, err := svc.fleetSvc.Get(id); err == nil {
			lastSeen = previous.LastSeen
		}
	}

	stats := decodeStats(registration.GetStatsJson())
	registered, err := svc.fleetSvc.Register(fleet.RegisterRequest{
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
			logger.Warn("Rejected agent %q: join token rejected", registration.GetName())
			svc.noteRejection(registration.GetName(), "join token rejected")
			return status.Error(codes.Unauthenticated, "invalid join token")
		}
		reason := "registration failed: " + err.Error()
		logger.Warn("Rejected agent %q: %s", registration.GetName(), reason)
		svc.noteRejection(registration.GetName(), reason)
		return status.Error(codes.Internal, reason)
	}
	device, err := svc.fleetSvc.Get(registered.DeviceID)
	if err != nil {
		reason := "failed to load the registered device: " + err.Error()
		svc.noteRejection(registration.GetName(), reason)
		return status.Error(codes.Internal, reason)
	}

	conn := &connection{
		deviceID:     device.ID,
		arch:         registration.GetArch(),
		buildHash:    registration.GetBuildHash(),
		stream:       stream,
		closed:       make(chan struct{}),
		disconnected: make(chan struct{}),
		pending:      make(map[string]chan *agentv1.AgentMessage),
		terms:        make(map[string]*terminalSubscribers),
		replayViews:  make(map[string]*TerminalOutput),
	}
	resumes := svc.reconcileJobs(device.ID, registration.GetJobs(), svc.abandonReason(lastSeen))

	response := &agentv1.MasterMessage{
		RequestId: first.RequestId,
		Payload: &agentv1.MasterMessage_RegisterResponse{
			RegisterResponse: &agentv1.RegisterResponse{
				DeviceId:          device.ID,
				DeviceToken:       registered.DeviceToken,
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

	svc.mu.Lock()
	if previous := svc.connections[device.ID]; previous != nil {
		// Hang up the old stream; its teardown must not undo the new connection.
		previous.replaced.Store(true)
		previous.close()
	}
	svc.connections[device.ID] = conn
	delete(svc.rejections, registration.GetName())
	svc.mu.Unlock()
	// Heartbeats no longer rewrite the device row, so clear any offline mark
	// here: one written by a late teardown of the previous stream would
	// otherwise survive until the next real disconnect and backdate it.
	_ = svc.fleetSvc.ClearOffline(device.ID)
	defer svc.disconnect(conn)

	logger.Info("Agent connected over gRPC: %s (%s)", device.Name, device.ID)
	svc.fleetSvc.Changed()
	if svc.onConnect != nil {
		go routine.SafeWrap(func() { svc.onConnect(device.ID) })
	}

	// Recv blocks, so it runs on its own goroutine. Returning from this
	// handler is the only way to end the stream from the master side, and
	// doing so also unblocks that goroutine.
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
			return nil
		case err := <-receiveErr:
			if !errors.Is(err, context.Canceled) {
				logger.Debug("Agent stream %s closed: %v", device.ID, err)
			}
			return nil
		case message := <-incoming:
			svc.handle(conn, message)
		}
	}
}

func (svc *Service) handle(conn *connection, message *agentv1.AgentMessage) {
	switch payload := message.Payload.(type) {
	case *agentv1.AgentMessage_Heartbeat:
		stats := decodeStats(payload.Heartbeat.GetStatsJson())
		if err := svc.fleetSvc.Heartbeat(conn.deviceID, stats); err != nil {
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
// metrics.SampleInterval. The timeout keeps a busy database from stalling the
// heartbeat dispatch loop.
func (svc *Service) recordMetrics(deviceID string, stats *system.Stats) {
	if svc.metrics == nil || stats == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := svc.metrics.Record(ctx, deviceID, time.Now().UTC(), metrics.SamplesFromStats(stats)); err != nil {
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
	for id, subscribers := range conn.terms {
		subscribers.close()
		delete(conn.terms, id)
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
	_ = svc.fleetSvc.SetOffline(conn.deviceID, "agent stream disconnected", time.Now().UTC())
	// A new stream may have attached between the check above and this write.
	// It clears the mark after attaching, so whichever of the two writes lands
	// last, a connected device does not stay marked offline.
	svc.mu.RLock()
	reconnected := svc.connections[conn.deviceID] != nil
	svc.mu.RUnlock()
	if reconnected {
		_ = svc.fleetSvc.ClearOffline(conn.deviceID)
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
	if err := json.Unmarshal([]byte(raw), &stats); err != nil {
		logger.Warn("Failed to decode agent stats: %v", err)
		return nil
	}
	return &stats
}

// abandonReason explains why an agent came back without jobs it was running.
// Away for longer than the grace period means the agent stopped them and
// exited (it could not reach the master, or the device was off); otherwise it
// was restarted (replaced, killed or crashed). lastSeen is zero for a new
// device. The master cannot tell these apart for sure, so the reason only
// states what it knows.
func (svc *Service) abandonReason(lastSeen time.Time) string {
	grace := time.Duration(svc.masterGraceSec.Load()) * time.Second
	if !lastSeen.IsZero() && grace > 0 && time.Since(lastSeen) >= grace {
		return "agent exited: away from the master for more than " + grace.String()
	}
	return "agent restarted"
}

// reconcileJobs settles job state when an agent (re)connects. For each job
// the agent holds, the master says where to resume or to forget it. Jobs the
// master is waiting on that the agent does not hold are abandoned: the agent
// process that ran them is gone, and reason says why.
func (svc *Service) reconcileJobs(deviceID string, states []*agentv1.JobState, reason string) []*agentv1.JobResume {
	held := make(map[string]bool, len(states))
	resumes := make([]*agentv1.JobResume, 0, len(states))
	for _, state := range states {
		acked, active, err := svc.jobs.Resume(deviceID, state.GetId())
		if err != nil {
			// Not knowing the job's status is not the same as knowing it is
			// gone. Keep the agent holding it and let the next reconnect
			// settle it, rather than telling the agent to drop a live job.
			logger.Warn("Failed to resume job %s on %s: %v", state.GetId(), deviceID, err)
			held[state.GetId()] = true
			resumes = append(resumes, &agentv1.JobResume{Id: state.GetId(), AckedSeq: acked})
			continue
		}
		if active {
			held[state.GetId()] = true
			if state.GetPid() > 0 {
				_ = svc.jobs.SetPID(state.GetId(), int(state.GetPid()))
			}
		}
		resumes = append(resumes, &agentv1.JobResume{Id: state.GetId(), AckedSeq: acked, Forget: !active})
	}
	abandoned, err := svc.jobs.AbandonMissingIDs(deviceID, held, reason)
	if err != nil {
		logger.Warn("Failed to reconcile jobs for %s: %v", deviceID, err)
	}
	for _, id := range abandoned {
		svc.emitJobChange(deviceID, id)
	}
	return resumes
}
