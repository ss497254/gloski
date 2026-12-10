package httpapi

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func gzipHandler(body string, contentType string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = io.WriteString(w, body)
	})
}

func TestGzipCompressesLargeJSON(t *testing.T) {
	body := `{"data":"` + strings.Repeat("x", 4096) + `"}`
	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()

	Gzip(gzipHandler(body, "application/json")).ServeHTTP(rec, req)

	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", rec.Header().Get("Content-Encoding"))
	}
	gz, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != body {
		t.Errorf("round trip mismatch: got %d bytes, want %d", len(raw), len(body))
	}
	if rec.Body.Len() >= len(body)/2 {
		t.Errorf("compressed body (%d) not much smaller than raw (%d)", rec.Body.Len(), len(body))
	}
}

func TestGzipPassesThroughSmallAndUnaccepted(t *testing.T) {
	small := gzipHandler("hello", "application/json")
	req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	Gzip(small).ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "hello" {
		t.Errorf("small body altered: encoding=%q body=%q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}

	big := gzipHandler(strings.Repeat("y", 4096), "application/json")
	req2 := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
	rec2 := httptest.NewRecorder()
	Gzip(big).ServeHTTP(rec2, req2)
	if rec2.Header().Get("Content-Encoding") != "" {
		t.Errorf("compressed without Accept-Encoding: gzip")
	}
}

func TestAcceptsGzipParsing(t *testing.T) {
	for header, want := range map[string]bool{
		"gzip":                true,
		"deflate, gzip":       true,
		"gzip;q=0":            false,
		"deflate, gzip;q=0.0": false,
		"br":                  false,
		"":                    false,
		"xgzip":               false,
	} {
		if got := AcceptsGzip(header); got != want {
			t.Errorf("AcceptsGzip(%q) = %v, want %v", header, got, want)
		}
	}
}

func TestGzipPassesThroughUpgradeAndRange(t *testing.T) {
	sawWrapped := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, isGzip := w.(*gzipResponseWriter)
		sawWrapped = isGzip
		_, _ = io.WriteString(w, strings.Repeat("z", 4096))
	})
	for _, tc := range []struct {
		name   string
		mutate func(r *http.Request)
	}{
		{"upgrade", func(r *http.Request) {
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Connection", "Upgrade")
		}},
		{"range", func(r *http.Request) { r.Header.Set("Range", "bytes=0-99") }},
	} {
		sawWrapped = false
		req := httptest.NewRequest(http.MethodGet, "/api/devices", nil)
		req.Header.Set("Accept-Encoding", "gzip")
		tc.mutate(req)
		Gzip(handler).ServeHTTP(httptest.NewRecorder(), req)
		if sawWrapped {
			t.Errorf("%s: request was wrapped in gzip writer", tc.name)
		}
	}
}
