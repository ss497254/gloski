package httpapi

import (
	"compress/gzip"
	"net/http"
	"strings"
)

// gzipMinBytes is the smallest body worth compressing: below it the gzip
// framing and CPU cost more than the bytes saved.
const gzipMinBytes = 1024

// Gzip compresses the responses that dominate first load and polling:
// static assets under /assets/ and JSON API responses of at least
// gzipMinBytes. WebSocket upgrades, range requests (resumable downloads),
// and everything else pass through untouched, so streaming and hijacked
// connections keep working exactly as before.
// AcceptsGzip parses an Accept-Encoding header for a usable gzip token:
// present and not refused with q=0 (a bare substring match would compress
// even for clients that explicitly said no).
func AcceptsGzip(header string) bool {
	for _, part := range strings.Split(header, ",") {
		parts := strings.Split(strings.TrimSpace(part), ";")
		if len(parts) == 0 || !strings.EqualFold(strings.TrimSpace(parts[0]), "gzip") {
			continue
		}
		for _, param := range parts[1:] {
			if strings.TrimSpace(param) == "q=0" || strings.TrimSpace(param) == "q=0.0" {
				return false
			}
		}
		return true
	}
	return false
}

func Gzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || !AcceptsGzip(r.Header.Get("Accept-Encoding")) ||
			r.Header.Get("Range") != "" || isUpgrade(r) {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w, request: r, status: http.StatusOK}
		next.ServeHTTP(gw, r)
		gw.finish()
	})
}

func isUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
		strings.Contains(strings.ToLower(r.Header.Get("Connection")), "upgrade")
}

type gzipResponseWriter struct {
	http.ResponseWriter
	request       *http.Request
	status        int
	statusWritten bool
	decided       bool
	compress      bool
	gz            *gzip.Writer
	buf           []byte
	headerSent    bool
}

// Unwrap returns the underlying writer so http.ResponseController deadline
// and full-duplex calls reach it instead of silently failing.
func (w *gzipResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzipResponseWriter) WriteHeader(status int) {
	// net/http semantics: only the first WriteHeader counts.
	if w.headerSent || w.statusWritten {
		return
	}
	w.statusWritten = true
	w.status = status
}

// eligible reports whether this response is worth compressing, decided from
// the handler's own headers at first write.
func (w *gzipResponseWriter) eligible() bool {
	if w.ResponseWriter.Header().Get("Content-Encoding") != "" {
		return false
	}
	if strings.HasPrefix(w.request.URL.Path, "/assets/") {
		return true
	}
	return strings.HasPrefix(w.ResponseWriter.Header().Get("Content-Type"), "application/json")
}

func (w *gzipResponseWriter) decide(compress bool) {
	w.decided = true
	w.compress = compress
	if w.compress {
		h := w.ResponseWriter.Header()
		h.Set("Content-Encoding", "gzip")
		h.Del("Content-Length")
		h.Add("Vary", "Accept-Encoding")
		w.gz = gzip.NewWriter(w.ResponseWriter)
	}
}

func (w *gzipResponseWriter) sendHeader() {
	if w.headerSent {
		return
	}
	w.headerSent = true
	w.ResponseWriter.WriteHeader(w.status)
}

// finish flushes whatever the handler left buffered: compressed when the
// body earned it, raw otherwise.
func (w *gzipResponseWriter) finish() {
	if !w.decided {
		// Body never reached the threshold: too small to compress.
		w.decide(false)
	}
	w.sendHeader()
	if w.compress {
		if len(w.buf) > 0 {
			_, _ = w.gz.Write(w.buf)
			w.buf = nil
		}
		_ = w.gz.Close()
		return
	}
	if len(w.buf) > 0 {
		_, _ = w.ResponseWriter.Write(w.buf)
		w.buf = nil
	}
}

func (w *gzipResponseWriter) Write(p []byte) (int, error) {
	if !w.decided {
		w.buf = append(w.buf, p...)
		if len(w.buf) < gzipMinBytes {
			return len(p), nil
		}
		w.decide(w.eligible())
		w.sendHeader()
		var err error
		if w.compress {
			_, err = w.gz.Write(w.buf)
		} else {
			_, err = w.ResponseWriter.Write(w.buf)
		}
		w.buf = nil
		if err != nil {
			return 0, err
		}
		return len(p), nil
	}
	w.sendHeader()
	if w.compress {
		return w.gz.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

// Flush implements http.Flusher so streaming handlers keep working: it
// forces the compress-or-passthrough decision and pushes out what is
// buffered.
func (w *gzipResponseWriter) Flush() {
	if !w.decided {
		w.decide(w.eligible())
	}
	w.sendHeader()
	if w.compress {
		if len(w.buf) > 0 {
			_, _ = w.gz.Write(w.buf)
			w.buf = nil
		}
		_ = w.gz.Flush()
	} else if len(w.buf) > 0 {
		_, _ = w.ResponseWriter.Write(w.buf)
		w.buf = nil
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
