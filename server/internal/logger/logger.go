// Package logger is the process log shared by the master and the agent. It is
// a thin setup layer over log/slog:
//
//   - readable text goes to stdout, or to a rotating file (lumberjack);
//   - the same records, as JSON, go to an optional sink, which is how logs
//     reach the master's log store;
//   - attributes carried in a context.Context, such as the trace ID, are added
//     to every line (slog-context).
//
// New code should log with slog.InfoContext(ctx, "message", "key", value) so a
// line carries its trace ID and searchable attributes. The printf helpers
// below remain for the many call sites that only have a sentence to say.
package logger

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	slogctx "github.com/veqryn/slog-context"
	"gopkg.in/natefinch/lumberjack.v2"
)

// Attribute keys shared by the master and the agent. The log store indexes
// these, so use them instead of inventing synonyms.
const (
	// KeyTrace is the ID of the browser request (or background run) that
	// caused a line. The same value appears on master and agent lines.
	KeyTrace = "trace"
	// KeyDevice is the ID of the device a line is about.
	KeyDevice = "device"
	// KeyRequest is the ID of one master-to-agent command.
	KeyRequest = "request"
	// KeyJob is a job ID.
	KeyJob = "job"
	// KeyCode is a stable error code from internal/errcode, such as
	// "agent_offline". The log store indexes it so /logs can filter by it.
	KeyCode = "code"
)

// ParseLevel converts a string log level to slog.Level. Unknown values are
// reported rather than quietly downgrading the log level to info.
func ParseLevel(s string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		fmt.Fprintf(os.Stderr, "warning: invalid log level %q, using info\n", s)
		return slog.LevelInfo
	}
}

var (
	level = new(slog.LevelVar)

	mu         sync.Mutex
	output     io.Writer = os.Stdout
	outputFile io.Closer
	sink       io.Writer
)

func init() {
	rebuildLocked()
}

// rebuildLocked installs the default logger for the current output and sink.
func rebuildLocked() {
	options := &slog.HandlerOptions{Level: level}
	handlers := []slog.Handler{slog.NewTextHandler(output, options)}
	if sink != nil {
		handlers = append(handlers, slog.NewJSONHandler(sink, options))
	}
	slog.SetDefault(slog.New(slogctx.NewHandler(slog.NewMultiHandler(handlers...), nil)))
}

// megabytes converts a byte limit to lumberjack's unit, which is whole
// megabytes with a minimum of one.
func megabytes(maxBytes int64) int {
	mb := int(maxBytes >> 20)
	if mb < 1 {
		mb = 1
	}
	return mb
}

// NewRotatingFile opens a log file that is rotated once it reaches maxBytes
// (rounded to whole megabytes), keeping one older file beside it.
func NewRotatingFile(path string, maxBytes int64) (io.WriteCloser, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	file := &lumberjack.Logger{Filename: path, MaxSize: megabytes(maxBytes), MaxBackups: 1}
	// lumberjack opens lazily; write nothing but fail now if the path is bad.
	if _, err := file.Write(nil); err != nil {
		return nil, err
	}
	return file, nil
}

// SetOutputFile sends the readable log to a rotating file instead of stdout.
func SetOutputFile(path string, maxBytes int64) error {
	file, err := NewRotatingFile(path, maxBytes)
	if err != nil {
		return err
	}
	mu.Lock()
	previous := outputFile
	output, outputFile = file, file
	rebuildLocked()
	mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
	return nil
}

// CloseOutputFile switches the readable log back to stdout and closes the
// log file, if one is open.
func CloseOutputFile() {
	mu.Lock()
	previous := outputFile
	output, outputFile = os.Stdout, nil
	rebuildLocked()
	mu.Unlock()
	if previous != nil {
		_ = previous.Close()
	}
}

// SetSink also sends every record to w as one JSON object per Write call. The
// writer must not block and must not log. A nil writer removes the sink.
func SetSink(w io.Writer) {
	mu.Lock()
	sink = w
	rebuildLocked()
	mu.Unlock()
}

// SetLevel sets the global log level.
func SetLevel(l slog.Level) {
	level.Set(l)
}

// LevelString returns the current global log level name.
func LevelString() string {
	switch level.Level() {
	case slog.LevelDebug:
		return "debug"
	case slog.LevelWarn:
		return "warn"
	case slog.LevelError:
		return "error"
	default:
		return "info"
	}
}

type traceKey struct{}

// WithTrace returns a context whose log lines carry the trace ID, and from
// which Trace can read it back to pass it on to another process.
func WithTrace(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(slogctx.Prepend(ctx, KeyTrace, id), traceKey{}, id)
}

// Trace returns the trace ID carried by ctx, or "".
func Trace(ctx context.Context) string {
	id, _ := ctx.Value(traceKey{}).(string)
	return id
}

// Debug logs a message at debug level.
func Debug(format string, args ...interface{}) {
	slog.Debug(fmt.Sprintf(format, args...))
}

// Info logs a message at info level.
func Info(format string, args ...interface{}) {
	slog.Info(fmt.Sprintf(format, args...))
}

// Warn logs a message at warn level.
func Warn(format string, args ...interface{}) {
	slog.Warn(fmt.Sprintf(format, args...))
}

// Error logs a message at error level.
func Error(format string, args ...interface{}) {
	slog.Error(fmt.Sprintf(format, args...))
}

// Fatal logs a message at error level and exits.
func Fatal(format string, args ...interface{}) {
	slog.Error(fmt.Sprintf(format, args...))
	os.Exit(1)
}
