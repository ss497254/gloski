package master

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"time"

	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"path/filepath"
	"strings"
)

func (t *Tower) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		httpapi.NotFound(w, "endpoint not found")
		return
	}

	clean := path.Clean("/" + r.URL.Path)
	status := http.StatusOK
	if clean != "/" && !isAppRoute(clean) {
		// Still serve the SPA so the browser can render its own not-found
		// page, but tell crawlers and proxies the route does not exist.
		status = http.StatusNotFound
	}
	if clean == "/" {
		t.writeIndex(w, status)
		return
	}

	if t.webDir != "" {
		file := filepath.Join(t.webDir, filepath.FromSlash(strings.TrimPrefix(clean, "/")))
		if info, err := os.Stat(file); err == nil && !info.IsDir() {
			if strings.HasPrefix(clean, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFile(w, r, file)
			return
		}
	} else if t.webFS != nil {
		// The dashboard is embedded in the master binary. Serve hashed assets
		// straight from it; client routes fall through to index.html below.
		name := strings.TrimPrefix(clean, "/")
		if name != "" && t.serveEmbedded(w, r, name, clean) {
			return
		}
	}

	// Client-side routes fall back to index.html; missing assets return 404.
	if path.Ext(clean) != "" {
		http.NotFound(w, r)
		return
	}
	t.writeIndex(w, status)
}

// serveEmbedded serves one embedded file. Large assets are stored gzipped
// (make build-web compresses files over 64KB, which is most of the bundle):
// gzip-capable clients get the stored bytes as-is, everyone else gets a
// decompressed stream. Reports false when the file does not exist.
func (t *Tower) serveEmbedded(w http.ResponseWriter, r *http.Request, name, clean string) bool {
	if gzFile, err := t.webFS.Open(name + ".gz"); err == nil {
		defer gzFile.Close()
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		contentType := mime.TypeByExtension(path.Ext(name))
		// Range and conditional requests need real byte semantics the stored
		// stream cannot offer, and an unknown extension needs sniffing:
		// decompress fully and let ServeContent handle all three.
		needsContent := contentType == "" || r.Header.Get("Range") != "" ||
			r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Modified-Since") != ""
		if !needsContent && httpapi.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Vary", "Accept-Encoding")
			w.Header().Set("Content-Encoding", "gzip")
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, gzFile)
			return true
		}
		gz, err := gzip.NewReader(gzFile)
		if err != nil {
			return false
		}
		defer gz.Close()
		if needsContent {
			data, err := io.ReadAll(gz)
			if err != nil {
				return false
			}
			modTime := time.Time{}
			if info, err := gzFile.Stat(); err == nil {
				modTime = info.ModTime()
			}
			http.ServeContent(w, r, name, modTime, bytes.NewReader(data))
			return true
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Vary", "Accept-Encoding")
		// The identity marker keeps the gzip middleware from recompressing
		// a stream we just paid to decompress.
		w.Header().Set("Content-Encoding", "identity")
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, gz)
		return true
	}
	if info, err := fs.Stat(t.webFS, name); err == nil && !info.IsDir() {
		if strings.HasPrefix(clean, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		http.FileServerFS(t.webFS).ServeHTTP(w, r)
		return true
	}
	return false
}

// isAppRoute mirrors the browser routes in web/src/App.tsx. Keep the two in
// sync when a page is added; an unknown path still gets the SPA body, but with
// a 404 status.
func isAppRoute(clean string) bool {
	parts := strings.Split(strings.Trim(clean, "/"), "/")
	switch parts[0] {
	case "":
		return true // "/"
	case "devices":
		switch len(parts) {
		case 1:
			return true
		case 2:
			return parts[1] != ""
		case 3:
			switch parts[2] {
			case "files", "terminal", "jobs", "settings", "services", "containers":
				return true
			}
		}
	case "settings", "scripts", "health", "logs":
		return len(parts) == 1
	}
	return false
}

func (t *Tower) writeIndex(w http.ResponseWriter, status int) {
	// The dashboard can be rebuilt while the master is running. Always read
	// index.html from disk so asset hashes stay in sync with web/dist; the
	// startup copy is only a fallback.
	index := t.indexHTML
	if t.webDir != "" {
		if data, err := os.ReadFile(filepath.Join(t.webDir, "index.html")); err == nil && len(data) > 0 {
			index = data
		}
	}
	if len(index) == 0 && t.webFS != nil {
		if data, err := fs.ReadFile(t.webFS, "index.html"); err == nil && len(data) > 0 {
			index = data
		}
	}
	if len(index) == 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(status)
		fmt.Fprint(w, placeholderHTML)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(status)
	w.Write(index)
}

// resolveWebDir returns the directory to serve the dashboard from, or "" to
// use the copy embedded in the binary. Only an explicit master.web_dir (or
// GLOSKI_MASTER_WEB_DIR) reads from disk; a stray web/dist directory beside
// the binary must not quietly replace the embedded build.
func resolveWebDir(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		return ""
	}
	if info, err := os.Stat(filepath.Join(configured, "index.html")); err == nil && !info.IsDir() {
		return configured
	}
	logger.Warn("Dashboard directory %s has no index.html; using the embedded dashboard", configured)
	return ""
}

func displayPath(dir string) string {
	if dir == "" {
		return "(dashboard not bundled; run make build)"
	}
	return dir
}

// webSource names where the dashboard comes from, for the startup log.
func (t *Tower) webSource() string {
	if t.webDir != "" {
		return t.webDir
	}
	if t.webFS != nil {
		return "embedded"
	}
	return ""
}

const placeholderHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Gloski Tower</title>
<style>
body{font:14px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace;background:#0b0f14;color:#c9d1d9;display:grid;place-items:center;height:100vh;margin:0}
main{max-width:42rem;padding:2rem}
h1{color:#7ee787;font-size:1.2rem}code{color:#79c0ff}
</style></head>
<body><main>
<h1>Gloski control tower is running</h1>
<p>The API is online, but the dashboard bundle was not found.</p>
<p>Build it with <code>make build</code> (or <code>make build-web</code> before <code>make build-server</code>) and restart the master, or point <code>master.web_dir</code> at <code>web/dist</code>.</p>
<p>API: <code>/api/tower/info</code> · <code>/api/devices</code></p>
</main></body></html>`
