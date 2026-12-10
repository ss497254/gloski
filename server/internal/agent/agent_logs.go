package agent

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

const (
	// logBufferLines bounds the agent's unsent log lines. While the master is
	// unreachable the oldest lines are dropped first; the log file on the
	// device still has them.
	logBufferLines = 2000
	logBatchLines  = 200
	logShipEvery   = 2 * time.Second
)

// logBuffer is the agent's log sink: it holds JSON log lines until the next
// batch goes to the master. It never blocks and never logs.
type logBuffer struct {
	mu    sync.Mutex
	lines [][]byte
}

func (b *logBuffer) Write(line []byte) (int, error) {
	stored := append([]byte(nil), line...)
	b.mu.Lock()
	b.lines = append(b.lines, stored)
	if extra := len(b.lines) - logBufferLines; extra > 0 {
		b.lines = append(b.lines[:0], b.lines[extra:]...)
	}
	b.mu.Unlock()
	return len(line), nil
}

// take removes and returns up to max of the oldest lines.
func (b *logBuffer) take(max int) [][]byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.lines) < max {
		max = len(b.lines)
	}
	batch := append([][]byte(nil), b.lines[:max]...)
	b.lines = append(b.lines[:0], b.lines[max:]...)
	return batch
}

// putBack returns lines that could not be sent to the front of the buffer.
func (b *logBuffer) putBack(batch [][]byte) {
	b.mu.Lock()
	b.lines = append(batch, b.lines...)
	if extra := len(b.lines) - logBufferLines; extra > 0 {
		b.lines = append(b.lines[:0], b.lines[extra:]...)
	}
	b.mu.Unlock()
}

// shipLogs sends buffered log lines to the master while a session is up.
// Lines written while disconnected go out with the first batch after the
// reconnect, so the master also learns why the stream dropped.
func (rt *Runtime) shipLogs(done <-chan struct{}) {
	if rt.logs == nil {
		return
	}
	ticker := time.NewTicker(logShipEvery)
	defer ticker.Stop()
	for {
		rt.flushLogs()
		select {
		case <-done:
			return
		case <-ticker.C:
		}
	}
}

// flushLogs sends every buffered line now. Lines that cannot be sent go back
// into the buffer for the next attempt. It is also called just before the
// agent obeys a Shutdown, so the master gets the lines that say why it stopped.
func (rt *Runtime) flushLogs() {
	if rt.logs == nil {
		return
	}
	for {
		batch := rt.logs.take(logBatchLines)
		if len(batch) == 0 {
			return
		}
		if err := rt.send(&agentv1.AgentMessage{
			Payload: &agentv1.AgentMessage_LogBatch{LogBatch: &agentv1.LogBatch{Lines: batch}},
		}); err != nil {
			rt.logs.putBack(batch)
			return
		}
	}
}

// commandContext returns the context a command is handled under, and logs
// that it arrived. Lines written with this context carry the trace ID of the
// browser request that caused the command.
func commandContext(message *agentv1.MasterMessage) context.Context {
	ctx := logger.WithTrace(context.Background(), message.GetTraceId())
	kind, routine := message.Describe()
	if kind == "" {
		return ctx
	}
	level := slog.LevelInfo
	if routine {
		level = slog.LevelDebug
	}
	slog.Log(ctx, level, "command received", "kind", kind, logger.KeyRequest, message.GetRequestId())
	return ctx
}

// logCommandFailure records why a command from the master failed on this
// device. Success is not logged again: the master logs the answer.
func logCommandFailure(ctx context.Context, kind, requestID, reason string) {
	if reason == "" {
		return
	}
	slog.WarnContext(ctx, "command failed", "kind", kind, logger.KeyRequest, requestID, "error", reason)
}
