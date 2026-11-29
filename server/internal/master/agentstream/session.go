package agentstream

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

type connection struct {
	deviceID string
	stream   agentv1.Agent_ConnectServer
	// arch and buildHash describe the agent binary on the other end.
	arch      string
	buildHash string

	// replaced is set when a newer connection took over this device, so this
	// one's teardown must not mark the device offline or abort its jobs.
	replaced      atomic.Bool
	statsMu       sync.Mutex
	statsInterval int32
	// closed ends the stream handler; closing it is how the master hangs up.
	closed       chan struct{}
	closeOnce    sync.Once
	disconnected chan struct{}

	sendMu      sync.Mutex // gRPC streams do not allow concurrent SendMsg
	mu          sync.Mutex
	pending     map[string]chan *agentv1.AgentMessage
	terms       map[string]*terminalSubscribers
	replayViews map[string]*TerminalOutput
}

// close makes the stream handler return, which ends the RPC for the agent.
func (conn *connection) close() {
	conn.closeOnce.Do(func() { close(conn.closed) })
}

func (conn *connection) send(message *agentv1.MasterMessage) error {
	conn.sendMu.Lock()
	defer conn.sendMu.Unlock()
	return conn.stream.Send(message)
}

func (conn *connection) respond(id string, message *agentv1.AgentMessage) {
	conn.mu.Lock()
	channel := conn.pending[id]
	conn.mu.Unlock()
	if channel == nil {
		return
	}
	select {
	case channel <- message:
	default:
	}
}

func (conn *connection) terminalOutput(id string, output *agentv1.TerminalOutput) {
	conn.mu.Lock()
	if token := output.GetReplayFor(); token != "" {
		// Replay belongs only to the browser that just attached; existing
		// viewers already have this text on their screen.
		viewer := conn.replayViews[token]
		delete(conn.replayViews, token)
		conn.mu.Unlock()
		if viewer != nil {
			viewer.push(output.GetData())
		}
		return
	}
	subscribers := conn.terms[id]
	if output.GetClosed() {
		delete(conn.terms, id)
	}
	conn.mu.Unlock()
	if subscribers == nil {
		return
	}
	subscribers.push(output.GetData())
	if output.GetClosed() {
		subscribers.close()
	}
}

// command sends a master command stamped with the trace ID carried by ctx and
// logs that it was sent. Actions are logged at info level, routine commands at
// debug level, and a failed send as a warning.
func (conn *connection) command(ctx context.Context, message *agentv1.MasterMessage) error {
	message.TraceId = logger.Trace(ctx)
	err := conn.send(message)

	kind, routine := message.Describe()
	level := slog.LevelInfo
	if routine {
		level = slog.LevelDebug
	}
	attrs := []slog.Attr{
		slog.String("kind", kind),
		slog.String(logger.KeyDevice, conn.deviceID),
		slog.String(logger.KeyRequest, message.GetRequestId()),
	}
	if err != nil {
		level = slog.LevelWarn
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	slog.LogAttrs(ctx, level, "agent command sent", attrs...)
	return err
}
