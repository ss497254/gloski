// Package logger is the process log shared by the master and the agent. It
// wraps slog with printf-style helpers so call sites stay short.
package logger

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

// ParseLevel converts a string log level to slog.Level.
func ParseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

var (
	level      = new(slog.LevelVar)
	outputMu   sync.Mutex
	outputFile *RotatingFile
)

func init() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	})))
}

// RotatingFile is an io.WriteCloser that caps a log file at maxBytes and keeps
// at most one rotated backup (<path>.1).
type RotatingFile struct {
	path     string
	maxBytes int64

	mu   sync.Mutex
	file *os.File
	size int64
}

// NewRotatingFile opens path for appending and rotates it to <path>.1 once
// writes would exceed maxBytes.
func NewRotatingFile(path string, maxBytes int64) (*RotatingFile, error) {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	var size int64
	if info, statErr := file.Stat(); statErr == nil {
		size = info.Size()
	}
	return &RotatingFile{
		path:     path,
		maxBytes: maxBytes,
		file:     file,
		size:     size,
	}, nil
}

// Write appends p to the log file, rotating to <path>.1 before exceeding maxBytes.
func (r *RotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return 0, os.ErrClosed
	}
	if r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		if err := r.rotateLocked(); err != nil {
			return 0, err
		}
	}
	n, err := r.file.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *RotatingFile) rotateLocked() error {
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
	_ = os.Rename(r.path, r.path+".1")
	file, err := os.OpenFile(r.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	r.file = file
	r.size = 0
	return nil
}

// Close closes the underlying file.
func (r *RotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		return nil
	}
	err := r.file.Close()
	r.file = nil
	return err
}

// SetOutputFile directs package logger output to a size-bounded rotating file.
func SetOutputFile(path string, maxBytes int64) error {
	rf, err := NewRotatingFile(path, maxBytes)
	if err != nil {
		return err
	}
	outputMu.Lock()
	prev := outputFile
	outputFile = rf
	slog.SetDefault(slog.New(slog.NewTextHandler(rf, &slog.HandlerOptions{
		Level: level,
	})))
	outputMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	return nil
}

// CloseOutputFile switches package logger output back to stdout and closes any
// active rotating log file.
func CloseOutputFile() {
	outputMu.Lock()
	prev := outputFile
	outputFile = nil
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: level,
	})))
	outputMu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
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
