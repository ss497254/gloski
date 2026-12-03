package master

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestResolveWebDirOnlyUsesExplicitDirectory(t *testing.T) {
	if got := resolveWebDir(""); got != "" {
		t.Fatalf("resolveWebDir(\"\") = %q, want empty (embedded)", got)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := resolveWebDir(dir); got != dir {
		t.Fatalf("resolveWebDir(%q) = %q", dir, got)
	}
	if got := resolveWebDir(filepath.Join(dir, "missing")); got != "" {
		t.Fatalf("resolveWebDir(missing) = %q, want empty", got)
	}
}

func TestServeSPAFromEmbeddedBundle(t *testing.T) {
	tower := &Tower{
		webFS: fstest.MapFS{
			"index.html":    &fstest.MapFile{Data: []byte("<html>embedded dashboard</html>")},
			"assets/app.js": &fstest.MapFile{Data: []byte("console.log('gloski')")},
		},
		indexHTML: []byte("<html>embedded dashboard</html>"),
	}

	cases := []struct {
		path        string
		status      int
		body        string
		contentType string
	}{
		{"/", http.StatusOK, "embedded dashboard", "text/html"},
		{"/devices", http.StatusOK, "embedded dashboard", "text/html"},
		{"/assets/app.js", http.StatusOK, "console.log", "text/javascript"},
		{"/missing.js", http.StatusNotFound, "", ""},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		tower.serveSPA(rec, req)

		if rec.Code != tc.status {
			t.Errorf("%s status = %d, want %d", tc.path, rec.Code, tc.status)
		}
		if tc.body != "" && !strings.Contains(rec.Body.String(), tc.body) {
			t.Errorf("%s body = %q, want it to contain %q", tc.path, rec.Body.String(), tc.body)
		}
		if tc.contentType != "" && !strings.HasPrefix(rec.Header().Get("Content-Type"), tc.contentType) {
			t.Errorf("%s content type = %q, want prefix %q", tc.path, rec.Header().Get("Content-Type"), tc.contentType)
		}
	}

	// Hashed assets are cached for a year; index.html never is.
	rec := httptest.NewRecorder()
	tower.serveSPA(rec, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "immutable") {
		t.Errorf("asset Cache-Control = %q, want immutable", got)
	}
	rec = httptest.NewRecorder()
	tower.serveSPA(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("index Cache-Control = %q, want no-cache", got)
	}
}
