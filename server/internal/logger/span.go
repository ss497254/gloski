package logger

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"time"
)

// Span is one timed operation inside a trace. Spans are written as ordinary
// slog records with msg="span", so they land in the same store and are found
// by the same trace ID as every other line.
type Span struct {
	ctx    context.Context
	op     string
	level  slog.Level
	id     string
	parent string
	start  time.Time
	attrs  []slog.Attr
	code   string
	done   bool
}

type spanKey struct{}

// KeySpan is the log attribute name for a span's own id.
const KeySpan = "span_id"

// KeyParentSpan is the log attribute name for the enclosing span's id, when any.
const KeyParentSpan = "parent_span_id"

// KeyKind is the span marker. It uses a distinct name because agent lines
// already use "kind" for the command kind (run_job, file_transfer, ...).
const KeyKind = "span_kind"

func randomID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

// StartSpan begins an operation. The returned context carries the span ID so
// nested operations link to it. level is the level used for a successful span;
// failures are always logged at error level.
func StartSpan(ctx context.Context, op string, level slog.Level) (context.Context, *Span) {
	parent, _ := ctx.Value(spanKey{}).(string)
	span := &Span{
		ctx: ctx, op: op, level: level,
		id: randomID(), parent: parent, start: time.Now(),
	}
	return context.WithValue(ctx, spanKey{}, span.id), span
}

// Attr adds a stable attribute to the span.
func (s *Span) Attr(key string, value any) {
	if s != nil && !s.done {
		s.attrs = append(s.attrs, slog.Any(key, value))
	}
}

// SetCode records the stable error code (internal/errcode) of a failed
// operation. It is written as the "code" attribute when the span ends.
func (s *Span) SetCode(code string) {
	if s != nil && !s.done && code != "" {
		s.code = code
	}
}

// Skip drops the span without writing a record.
func (s *Span) Skip() {
	if s != nil {
		s.done = true
	}
}

// End writes the span once. Passing an error marks it failed and logs at error
// level. It is safe to defer End(nil) and call End(err) on the error path only
// if you guard the call; the first call wins.
func (s *Span) End(err error) {
	if s == nil || s.done {
		return
	}
	s.done = true
	level := s.level
	if err != nil {
		level = slog.LevelError
	}
	attrs := []slog.Attr{
		slog.String(KeyKind, "span"),
		slog.String("op", s.op),
		slog.String(KeySpan, s.id),
		slog.String(KeyParentSpan, s.parent),
		slog.Int64("ms", time.Since(s.start).Milliseconds()),
		slog.Bool("ok", err == nil),
	}
	if err != nil {
		attrs = append(attrs, slog.String("error", err.Error()))
	}
	if s.code != "" {
		attrs = append(attrs, slog.String(KeyCode, s.code))
	}
	attrs = append(attrs, s.attrs...)
	slog.LogAttrs(s.ctx, level, "span", attrs...)
}

// SpanID returns the span ID carried by ctx, or "".
func SpanID(ctx context.Context) string {
	id, _ := ctx.Value(spanKey{}).(string)
	return id
}
