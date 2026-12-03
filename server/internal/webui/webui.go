// Package webui embeds the built dashboard so the master is one binary that
// can be copied anywhere and run without a web/dist directory beside it.
//
// "make build-web" writes the Vite output into dist/ before the master is
// compiled. A fresh clone has only dist/.gitkeep, which keeps //go:embed happy;
// in that case FS reports no dashboard and the master serves its placeholder
// page. Set master.web_dir (or GLOSKI_MASTER_WEB_DIR) to keep serving a bundle
// from disk while working on the frontend.
package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var files embed.FS

// FS returns the embedded dashboard, or nil when the master was built without
// one. Callers can rely on index.html being present when FS is non-nil.
func FS() fs.FS {
	sub, err := fs.Sub(files, "dist")
	if err != nil {
		return nil
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil
	}
	return sub
}
