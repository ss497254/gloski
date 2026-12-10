package master

import (
	"context"
	"os"
	"path"
	"time"

	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/master/agentstream"
)

// fileOpRunner copies (or moves) items from one device to another. Folders
// are walked with list requests on the source and sent file by file; the
// target receives each file as "<name>.gloski-part" and renames it when
// complete. A new folder is built under "<folder>.gloski-part" and renamed
// into place at the end, so a cancelled copy leaves nothing under the real
// name (an overwrite merges into the existing folder instead).
type fileOpRunner struct {
	agents  *agentstream.Service
	devices *deviceHandlers
	manager *fileOpManager
	op      *fileOperation

	source, target string
	mode, conflict string
	destination    string
	items          []string

	// direct is true while files go straight from device to device. The
	// first time the target cannot reach the source it turns false and the
	// rest of the operation uses the master.
	direct      bool
	dialTimeout time.Duration
	// idle fails a master-path file that moves no data for this long.
	idle time.Duration

	bytesDone int64
	filesDone int
	problems  int
	// logCtx carries the operation's trace for log lines.
	logCtx context.Context
}

// copyStep is one entry of a walked item.
type copyStep struct {
	src     string // path on the source device
	rel     string // path below the item's root; "" for the root itself
	mode    os.FileMode
	size    int64
	modTime time.Time
	link    string
}

// destIn is this step's path inside the copy root (the .part folder while a
// folder is being built, the target once it is in place).
func (s copyStep) destIn(root string) string {
	if s.rel == "" {
		return root
	}
	return path.Join(root, s.rel)
}

func (s copyStep) isDir() bool     { return s.mode.IsDir() }
func (s copyStep) isLink() bool    { return s.mode&os.ModeSymlink != 0 }
func (s copyStep) isRegular() bool { return s.mode.IsRegular() }

// itemPlan is one top-level item: where it goes and what it holds.
type itemPlan struct {
	src    string
	target string
	merge  bool // an overwrite into an existing folder
	result copyItemResult
	steps  []copyStep
	// failed and skipped count problems inside the item; a move deletes the
	// source only when both are zero.
	failed  int
	skipped int
}

// errFileOpStopped carries the reason a whole operation stopped (a device
// went offline, or the owner cancelled).
type errFileOpStopped struct{ err error }

func (e *errFileOpStopped) Error() string { return e.err.Error() }

// entryMode reads the mode of a listing entry, guessing from the type when
// the device did not send one.
func entryMode(entry files.FileEntry) os.FileMode {
	if entry.Mode != 0 {
		return os.FileMode(entry.Mode)
	}
	if entry.Type == "directory" {
		return os.ModeDir | 0o755
	}
	return 0o644
}

func stepFromEntry(entry files.FileEntry, src, rel string) copyStep {
	return copyStep{src: src, rel: rel, mode: entryMode(entry), size: entry.Size, modTime: entry.Modified, link: entry.LinkTarget}
}
