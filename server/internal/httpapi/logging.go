package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/observability"
)

// bodyCap is the logged-body ceiling from observability (larger while broad
// capture is on). File contents, uploads and terminal traffic are never
// logged.
func bodyCap() int { return observability.BodyCap() }

// requestIDHeader carries the same id in the browser console and the master
// log, so one user action can be followed across both.
const requestIDHeader = "X-Request-ID"

// responseWriter captures the status and a bounded copy of a JSON response.
// It keeps Hijack and Flush so WebSockets and streaming still work.
type responseWriter struct {
	http.ResponseWriter
	status    int
	body      bytes.Buffer
	capture   bool
	truncated bool
	cap       int
	bytesOut  int64
	// errCode is the stable error code the handler answered with, if any.
	errCode string
}

func (rw *responseWriter) recordErrorCode(code string) { rw.errCode = code }

func (rw *responseWriter) WriteHeader(code int) {
	if rw.status == 0 {
		rw.status = code
	}
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(p []byte) (int, error) {
	rw.bytesOut += int64(len(p))
	if rw.capture && strings.HasPrefix(rw.Header().Get("Content-Type"), "application/json") {
		remaining := rw.cap - rw.body.Len()
		if remaining < 0 {
			remaining = 0
		}
		if len(p) > remaining {
			rw.truncated = true
		}
		_, _ = rw.body.Write(p[:min(len(p), remaining)])
	}
	return rw.ResponseWriter.Write(p)
}

func (rw *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hijacker, ok := rw.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func (rw *responseWriter) Flush() {
	if flusher, ok := rw.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap lets http.ResponseController reach optional features of the real
// writer, as gorilla/websocket and streaming handlers expect.
func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

func (rw *responseWriter) code() int {
	if rw.status == 0 {
		return http.StatusOK
	}
	return rw.status
}

// Logging returns a middleware that records one line per API call: a request
// id, who called it, what went in, what came back, the status and the time it
// took. Read requests are debug-level; writes and failures are info-level so
// a user action is visible in the default log.
func Logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/api/health" || path == "/healthz" || strings.HasPrefix(path, "/assets/") || strings.HasPrefix(path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}

		id := r.Header.Get(requestIDHeader)
		if len(id) == 0 || len(id) > 64 || strings.ContainsAny(id, "\r\n") {
			id = uuid.NewString()
		}
		w.Header().Set(requestIDHeader, id)

		capture := logBodies(path) && !observability.IsLean()
		requestBody := "-"
		if capture {
			requestBody = captureRequestBody(r)
		}
		// The request ID is the trace ID: everything this request causes, on the
		// master and on agents, is logged with it.
		ctx := logger.WithTrace(r.Context(), id)
		ctx, span := logger.StartSpan(ctx, r.Method+" "+path, slog.LevelInfo)
		start := time.Now()

		var bytesIn int64
		if r.Body != nil {
			r.Body = countingReader{source: r.Body, count: &bytesIn}
		}
		wrapped := &responseWriter{ResponseWriter: w, capture: capture, cap: bodyCap()}
		req := r.WithContext(ctx)

		finish := func(spanErr error) {
			elapsed := time.Since(start)
			status := wrapped.code()
			if spanErr != nil && status < http.StatusBadRequest {
				status = http.StatusInternalServerError
			}
			level := requestLogLevel(r.Method, path, status)
			route := req.Pattern
			if route == "" {
				route = r.Method + " " + path
			}
			attrs := []slog.Attr{
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.String("route", capValue(route, 256)),
				slog.Int("status", status),
				slog.Int64("ms", elapsed.Milliseconds()),
			}
			attrs = append(attrs, callerAttrs(r, route, bytesIn, wrapped.bytesOut)...)
			if deviceID := devicePathID(path); deviceID != "" {
				attrs = append(attrs, slog.String(logger.KeyDevice, deviceID))
			}
			if wrapped.errCode != "" {
				attrs = append(attrs, slog.String(logger.KeyCode, wrapped.errCode))
			}
			// Parsing the captured bodies (unmarshal, redact, re-marshal)
			// costs more than the rest of the line together, so only do it
			// when this level will actually be emitted — routine successful
			// reads are debug lines the default level drops.
			willLog := slog.Default().Enabled(ctx, level)
			if requestBody != "-" && willLog {
				attrs = append(attrs, slog.String("req", requestBody))
			}
			if willLog {
				if response := loggedResponse(wrapped); response != "-" {
					attrs = append(attrs, slog.String("res", response))
					if reason := errorFromBody(wrapped.body.Bytes()); reason != "" {
						attrs = append(attrs, slog.String("error", reason))
					}
				}
			}
			slog.LogAttrs(ctx, level, "api", attrs...)

			// A span for every read at "full"; at quieter levels only actions
			// and failures are kept. Lean records no spans.
			if !observability.IsLean() && (status >= http.StatusBadRequest || r.Method != http.MethodGet || observability.IsFull()) {
				if spanErr == nil {
					if status >= http.StatusBadRequest {
						spanErr = fmt.Errorf("http %d", status)
					}
				}
				span.Attr("status", status)
				span.Attr("route", capValue(route, 256))
				span.Attr("device", devicePathID(path))
				span.SetCode(wrapped.errCode)
				span.End(spanErr)
			} else {
				span.Skip()
			}
		}

		defer func() {
			if recovered := recover(); recovered != nil {
				finish(fmt.Errorf("panic: %v", recovered))
				if recovered == http.ErrAbortHandler {
					panic(http.ErrAbortHandler)
				}
				panic(recovered)
			}
			finish(nil)
		}()

		next.ServeHTTP(wrapped, req)
	})
}

// requestLogLevel picks the level for one API call. Page and static file
// requests are not actions and stay at debug. An unrecognised /api/v1 path is
// a probe by an external OpenAI-compatible client, not a Gloski failure.
func requestLogLevel(method, path string, status int) slog.Level {
	switch {
	case status >= http.StatusInternalServerError:
		return slog.LevelError
	case strings.HasPrefix(path, "/agent/"):
		if status >= http.StatusBadRequest {
			return slog.LevelWarn
		}
		return slog.LevelDebug
	case !strings.HasPrefix(path, "/api/"):
		return slog.LevelDebug
	case strings.HasPrefix(path, "/api/v1/") && status == http.StatusNotFound:
		return slog.LevelDebug
	case status >= http.StatusBadRequest:
		return slog.LevelWarn
	case method != http.MethodGet:
		return slog.LevelInfo
	}
	return slog.LevelDebug
}

// devicePathID returns the device ID in /api/devices/{id}/..., or "". The
// middleware runs before routing, so the path is read directly.
func devicePathID(path string) string {
	rest, ok := strings.CutPrefix(path, "/api/devices/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	if id == "deploy" {
		return ""
	}
	return id
}

// logBodies reports whether a route may have its JSON bodies logged. File
// contents and job output are user data: their metadata is useful in a log,
// but the bytes themselves are not.
func logBodies(path string) bool {
	if strings.HasPrefix(path, "/agent/") {
		return false
	}
	if strings.Contains(path, "/api/files/read") ||
		strings.Contains(path, "/api/files/write") ||
		strings.Contains(path, "/api/files/download") ||
		strings.Contains(path, "/api/files/upload") ||
		strings.HasSuffix(path, "/logs") {
		return false
	}
	return true
}

// captureRequestBody reads a bounded prefix of a JSON body and puts it back
// so handlers still see the full request. Other content types, including
// multipart uploads, are left untouched.
func captureRequestBody(r *http.Request) string {
	if r.Body == nil {
		return "-"
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return "-"
	}
	cap := bodyCap()
	prefix, err := io.ReadAll(io.LimitReader(r.Body, int64(cap)+1))
	// Restore the handler's body even when the logging read failed, so a
	// broken capture cannot turn into a broken request.
	r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(prefix), r.Body))
	if err != nil {
		return "-"
	}
	if len(prefix) > cap {
		return fmt.Sprintf("<json body over %d bytes>", cap)
	}
	return loggedJSON(prefix)
}

// loggedResponse describes a captured body without pretending a truncated
// JSON prefix is a whole document.
func loggedResponse(rw *responseWriter) string {
	if rw.truncated {
		return fmt.Sprintf("<json body over %d bytes>", bodyCap())
	}
	return loggedJSON(rw.body.Bytes())
}

// loggedJSON redacts secrets and caps the text. A body that is not JSON is
// described rather than printed, so a binary file never lands in the log.
func loggedJSON(body []byte) string {
	if len(bytes.TrimSpace(body)) == 0 {
		return "-"
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return "<not-json>"
	}
	cleaned, err := json.Marshal(redact(value))
	if err != nil {
		return "<not-json>"
	}
	text := string(cleaned)
	if len(text) > bodyCap() {
		text = text[:bodyCap()] + "…"
	}
	return text
}

// redact removes values of sensitive fields at any depth.
func redact(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			if sensitiveKey(key) {
				typed[key] = "[redacted]"
			} else {
				typed[key] = redact(item)
			}
		}
	case []any:
		for i, item := range typed {
			typed[i] = redact(item)
		}
	}
	return value
}

func sensitiveKey(key string) bool {
	key = strings.ToLower(key)
	for _, word := range []string{"token", "password", "secret", "key", "authorization", "credential"} {
		if strings.Contains(key, word) {
			return true
		}
	}
	return false
}
