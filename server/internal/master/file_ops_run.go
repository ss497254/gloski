package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/proto/agentv1"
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

func (r *fileOpRunner) list(ctx context.Context, deviceID, dir string) ([]files.FileEntry, error) {
	result, err := r.agents.File(ctx, deviceID, fileListRequest(dir))
	if err != nil {
		return nil, err
	}
	if result.GetCode() != 0 {
		return nil, &agentstream.RemoteError{Message: result.GetMessage()}
	}
	var parsed files.ListResponse
	if err := json.Unmarshal([]byte(result.GetEntriesJson()), &parsed); err != nil {
		return nil, fmt.Errorf("unreadable listing of %s: %w", dir, err)
	}
	return parsed.Entries, nil
}

// fileOp runs one file request and turns a device-side failure into an error.
func (r *fileOpRunner) fileOp(ctx context.Context, deviceID string, request *agentv1.FileRequest) error {
	result, err := r.agents.File(ctx, deviceID, request)
	if err != nil {
		return err
	}
	if result.GetCode() != 0 {
		return &agentstream.RemoteError{Message: result.GetMessage()}
	}
	return nil
}

// stopping reports an error that ends the whole operation: cancelled, or a
// device that is no longer connected (every further step would fail too).
func stopping(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &errFileOpStopped{err: ctx.Err()}
	}
	if err != nil && agentErrorCode(err) == errcode.AgentOffline {
		return &errFileOpStopped{err: err}
	}
	return nil
}

func (r *fileOpRunner) problem(plan *itemPlan, src string, err error) {
	plan.failed++
	r.problems++
	code := transferErrorCode(err)
	if plan.result.Error == "" {
		plan.result.Error, plan.result.Code = err.Error(), code
	}
	r.op.update(false, func(view *fileOpView) {
		switch {
		case len(view.Errors) < maxFileOpProblems-1:
			view.Errors = append(view.Errors, fileOpProblem{Path: src, Error: err.Error(), Code: code})
		case len(view.Errors) == maxFileOpProblems-1:
			view.Errors = append(view.Errors, fileOpProblem{Error: "more errors are not listed; see the logs for this trace"})
		}
	})
	slog.WarnContext(r.opContext(), "file operation item failed", "path", src, "error", err.Error(), logger.KeyCode, code)
}

func (r *fileOpRunner) skip(plan *itemPlan, src, reason string) {
	plan.skipped++
	r.op.update(false, func(view *fileOpView) {
		if len(view.Skipped) < maxFileOpProblems {
			view.Skipped = append(view.Skipped, fileOpSkip{Path: src, Reason: reason})
		}
	})
}

// opContext is the operation's context for log lines.
func (r *fileOpRunner) opContext() context.Context {
	if r.logCtx != nil {
		return r.logCtx
	}
	return context.Background()
}

// run does the whole operation and records its outcome. It never returns
// with the operation still marked running.
func (r *fileOpRunner) run(ctx context.Context) {
	ctx, span := logger.StartSpan(ctx, "files."+r.mode+"_between_devices", slog.LevelInfo)
	r.logCtx = ctx
	span.Attr("source_device", r.source)
	span.Attr("target_device", r.target)
	span.Attr("items", len(r.items))
	span.Attr("destination", r.destination)
	span.Attr("conflict", r.conflict)
	span.Attr("operation", r.op.snapshot().ID)

	state, message, code := fileOpFailed, "the operation stopped unexpectedly", errcode.TransferFailed
	defer func() {
		r.manager.finish(r.op, state, message, code)
		view := r.op.snapshot()
		span.Attr("path", view.Path)
		if view.PathReason != "" {
			span.Attr("path_reason", view.PathReason)
		}
		span.Attr("files", view.FilesDone)
		span.Attr("bytes", view.BytesDone)
		span.Attr("errors", r.problems)
		var failure error
		if state != fileOpDone {
			span.SetCode(code)
			failure = errors.New(message)
		}
		span.End(failure)
	}()

	plans, err := r.scan(ctx)
	if err == nil {
		r.op.update(true, func(view *fileOpView) { view.Phase = "copying" })
		for _, plan := range plans {
			if err = r.copyItem(ctx, plan); err != nil {
				break
			}
		}
	}

	results := make([]copyItemResult, 0, len(plans))
	failed := 0
	for _, plan := range plans {
		if plan.result.Status == "" {
			plan.result.Status, plan.result.Error = "error", "not attempted"
		}
		if plan.result.Status == "error" {
			failed++
		}
		results = append(results, plan.result)
	}
	r.op.update(true, func(view *fileOpView) { view.Results = results })

	var stopped *errFileOpStopped
	switch {
	case errors.As(err, &stopped) && errors.Is(stopped.err, context.Canceled):
		state, message, code = fileOpCancelled, "cancelled", errcode.FileOpCancelled
	case err != nil:
		state, message, code = fileOpFailed, err.Error(), transferErrorCode(err)
		if stopped != nil {
			code = agentErrorCode(stopped.err)
		}
	case failed > 0 || r.problems > 0:
		state = fileOpFailed
		message = fmt.Sprintf("%d of %d item(s) had errors", max(failed, 1), len(plans))
		code = ""
		for _, plan := range plans {
			if plan.result.Code != "" {
				code = plan.result.Code
				break
			}
		}
	default:
		state, message, code = fileOpDone, "", ""
	}
}

// scan resolves each item's target on the destination device and walks the
// source folders, so the totals are known before any byte moves.
func (r *fileOpRunner) scan(ctx context.Context) ([]*itemPlan, error) {
	existing := map[string]files.FileEntry{}
	destEntries, err := r.list(ctx, r.target, r.destination)
	if err != nil {
		if stop := stopping(ctx, err); stop != nil {
			return nil, stop
		}
		return nil, fmt.Errorf("cannot list the destination %s on the target device: %w", r.destination, err)
	}
	for _, entry := range destEntries {
		existing[entry.Name] = entry
	}

	parents := map[string]map[string]files.FileEntry{}
	parentErrs := map[string]error{}
	plans := make([]*itemPlan, 0, len(r.items))
	totalFiles, totalBytes := 0, int64(0)
	for _, item := range r.items {
		plan := &itemPlan{src: item, result: copyItemResult{Path: item}}
		plans = append(plans, plan)
		parent := path.Dir(item)
		if parents[parent] == nil && parentErrs[parent] == nil {
			entries, err := r.list(ctx, r.source, parent)
			if stop := stopping(ctx, err); stop != nil {
				return plans, stop
			}
			if err != nil {
				parentErrs[parent] = err
			} else {
				parents[parent] = map[string]files.FileEntry{}
			}
			for _, entry := range entries {
				parents[parent][entry.Name] = entry
			}
		}
		if err := parentErrs[parent]; err != nil {
			plan.result.Status, plan.result.Error, plan.result.Code = "error", err.Error(), agentErrorCode(err)
			continue
		}
		name := path.Base(item)
		entry, ok := parents[parent][name]
		if !ok {
			plan.result.Status, plan.result.Error, plan.result.Code = "error", item+": no such file or directory", errcode.FileNotFound
			continue
		}
		root := stepFromEntry(entry, item, "")
		if !root.isDir() && !root.isLink() && !root.isRegular() {
			plan.result.Status, plan.result.Error, plan.result.Code = "skipped", files.ErrSpecialFile.Error(), errcode.SpecialFileSkipped
			r.skip(plan, item, files.ErrSpecialFile.Error())
			continue
		}

		plan.target = path.Join(r.destination, name)
		if found, exists := existing[name]; exists {
			switch r.conflict {
			case files.ConflictSkip:
				plan.result.Status, plan.result.Target = "skipped", plan.target
				r.skip(plan, item, "already exists on the target device")
				continue
			case files.ConflictRename:
				for n := 1; ; n++ {
					candidate := files.NumberedName(name, n)
					if _, taken := existing[candidate]; !taken {
						plan.target = path.Join(r.destination, candidate)
						existing[candidate] = files.FileEntry{Name: candidate}
						break
					}
				}
			case files.ConflictOverwrite:
				targetIsDir := entryMode(found).IsDir()
				if root.isDir() != targetIsDir {
					plan.result.Status, plan.result.Error, plan.result.Code = "error", files.ErrTypeMismatch.Error(), ""
					continue
				}
				plan.merge = root.isDir()
			default:
				plan.result.Status, plan.result.Error, plan.result.Code = "error", plan.target+" already exists", errcode.FileExists
				continue
			}
		}
		existing[path.Base(plan.target)] = entry

		plan.steps = append(plan.steps, root)
		if root.isDir() {
			if err := r.walk(ctx, plan, item, ""); err != nil {
				return plans, err
			}
		}
		for _, step := range plan.steps {
			if step.isRegular() {
				totalFiles++
				totalBytes += step.size
			}
		}
		r.op.update(false, func(view *fileOpView) {
			view.FilesTotal, view.BytesTotal = totalFiles, totalBytes
		})
	}
	r.op.update(true, func(view *fileOpView) {
		view.FilesTotal, view.BytesTotal = totalFiles, totalBytes
	})
	return plans, nil
}

// walk adds the contents of the source folder dir to plan.
func (r *fileOpRunner) walk(ctx context.Context, plan *itemPlan, dir, rel string) error {
	r.op.update(false, func(view *fileOpView) { view.Current = dir })
	entries, err := r.list(ctx, r.source, dir)
	if stop := stopping(ctx, err); stop != nil {
		return stop
	}
	if err != nil {
		r.problem(plan, dir, err)
		return nil
	}
	for _, entry := range entries {
		step := stepFromEntry(entry, path.Join(dir, entry.Name), path.Join(rel, entry.Name))
		plan.steps = append(plan.steps, step)
		if step.isDir() {
			if err := r.walk(ctx, plan, step.src, step.rel); err != nil {
				return err
			}
		}
	}
	return nil
}

// copyItem copies one planned item and, for a move, deletes its source when
// every part of it arrived.
func (r *fileOpRunner) copyItem(ctx context.Context, plan *itemPlan) error {
	if plan.result.Status != "" {
		return nil // already settled while scanning
	}
	if err := stopping(ctx, nil); err != nil {
		return err
	}
	root := plan.target
	building := plan.steps[0].isDir() && !plan.merge
	if building {
		root = plan.target + files.PartSuffix
		// A part folder left by an earlier interrupted copy is not resumed.
		_ = r.fileOp(ctx, r.target, fileDeleteRequest(root))
	}

	var folders []copyStep
	for _, step := range plan.steps {
		dst := root
		if step.rel != "" {
			dst = path.Join(root, step.rel)
		}
		var err error
		switch {
		case step.isDir():
			err = r.fileOp(ctx, r.target, &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_MKDIR, Path: dst, Meta: &agentv1.FileMeta{}})
			if err == nil {
				folders = append(folders, step)
			}
		case step.isLink():
			err = r.fileOp(ctx, r.target, &agentv1.FileRequest{Op: agentv1.FileOp_FILE_OP_SYMLINK, Path: dst, NewPath: step.link})
		case step.isRegular():
			err = r.copyFile(ctx, step, dst)
		default:
			r.skip(plan, step.src, files.ErrSpecialFile.Error())
			continue
		}
		if stop := stopping(ctx, err); stop != nil {
			r.abandon(plan, building, root, stop)
			return stop
		}
		if err != nil {
			r.problem(plan, step.src, err)
		}
	}

	// Folder modes and times last, deepest first: writing children changes a
	// folder's time, and a read-only folder could not receive them.
	for i := len(folders) - 1; i >= 0; i-- {
		step := folders[i]
		dst := root
		if step.rel != "" {
			dst = path.Join(root, step.rel)
		}
		err := r.fileOp(ctx, r.target, &agentv1.FileRequest{
			Op: agentv1.FileOp_FILE_OP_SET_META, Path: dst,
			Meta: &agentv1.FileMeta{Mode: uint32(step.mode), ModTimeUnixNano: step.modTime.UnixNano()},
		})
		if stop := stopping(ctx, err); stop != nil {
			r.abandon(plan, building, root, stop)
			return stop
		}
		if err != nil {
			r.problem(plan, step.src, err)
		}
	}
	if building {
		if err := r.fileOp(ctx, r.target, fileRenameRequest(root, plan.target)); err != nil {
			if stop := stopping(ctx, err); stop != nil {
				r.abandon(plan, building, root, stop)
				return stop
			}
			r.problem(plan, plan.src, fmt.Errorf("could not move the finished copy into place: %w", err))
		}
	}

	plan.result.Target = plan.target
	for _, step := range plan.steps {
		if step.isRegular() {
			plan.result.Bytes += step.size
		}
	}
	if plan.failed > 0 {
		plan.result.Status = "error"
		if plan.failed > 1 {
			plan.result.Error = fmt.Sprintf("%d files failed; first: %s", plan.failed, plan.result.Error)
		}
		return nil
	}
	plan.result.Status = "ok"
	if r.mode == "move" {
		if plan.skipped > 0 {
			plan.result.Status, plan.result.Error = "error", "copied, but the source was kept because some files were skipped"
			return nil
		}
		if err := r.fileOp(ctx, r.source, fileDeleteRequest(plan.src)); err != nil {
			plan.result.Status = "error"
			plan.result.Error = "copied, but could not remove the source: " + err.Error()
			plan.result.Code = agentErrorCode(err)
			r.problems++
		}
	}
	return nil
}

// abandon cleans up after an operation stopped inside an item: a folder
// being built under its part name is removed, so nothing half-copied is left
// under the real name.
func (r *fileOpRunner) abandon(plan *itemPlan, building bool, root string, cause error) {
	plan.result.Status, plan.result.Error, plan.result.Code = "error", cause.Error(), agentErrorCode(cause)
	if !building {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := r.fileOp(ctx, r.target, fileDeleteRequest(root)); err != nil {
		slog.Warn("could not remove a partial copy", "device", r.target, "path", root, "error", err.Error())
	}
}

// copyFile sends one regular file, directly when the devices can reach each
// other and through the master otherwise.
func (r *fileOpRunner) copyFile(ctx context.Context, step copyStep, dst string) error {
	meta := &agentv1.FileMeta{Mode: uint32(step.mode), ModTimeUnixNano: step.modTime.UnixNano()}
	base := r.bytesDone
	progress := func(written int64) {
		r.op.update(false, func(view *fileOpView) { view.BytesDone = base + written })
	}
	r.op.update(false, func(view *fileOpView) { view.Current = step.src })

	var written int64
	var err error
	sent := false
	if r.direct {
		var fallback fallbackKind
		var reason string
		written, fallback, reason, err = r.directFile(ctx, step.src, dst, meta, progress)
		switch fallback {
		case noFallback:
			sent = true
		case fallbackAll:
			r.direct = false
			r.op.update(true, func(view *fileOpView) { view.Path, view.PathReason = fileOpMaster, reason })
			slog.InfoContext(ctx, "direct transfer unavailable, using the master", "source_device", r.source, "target_device", r.target, "reason", reason, logger.KeyCode, errcode.PeerUnreachable)
		case fallbackFile:
			slog.InfoContext(ctx, "direct transfer failed for one file, using the master", "path", step.src, "reason", reason)
		}
	}
	if !sent {
		progress(0)
		written, err = r.masterFile(ctx, step.src, dst, meta, progress)
	}
	if err != nil {
		r.bytesDone = base
		r.op.update(false, func(view *fileOpView) { view.BytesDone = base })
		return err
	}
	r.bytesDone = base + written
	r.filesDone++
	done := r.filesDone
	r.op.update(false, func(view *fileOpView) { view.BytesDone, view.FilesDone = base+written, done })
	return nil
}

type fallbackKind int

const (
	noFallback   fallbackKind = iota
	fallbackFile              // this file goes through the master
	fallbackAll               // the devices cannot reach each other: the rest too
)

// directFile asks the source to serve the file and the target to pull it.
// When the target reaches no address, nothing was written and the caller
// falls back to the master path.
func (r *fileOpRunner) directFile(ctx context.Context, src, dst string, meta *agentv1.FileMeta, progress func(int64)) (int64, fallbackKind, string, error) {
	id := uuid.NewString()
	served, err := r.agents.ServeTransfer(ctx, r.source, &agentv1.ServeTransfer{
		TransferId: id, Path: src, IdleTimeoutSec: int32(r.idle / time.Second),
	})
	if err != nil {
		if stopping(ctx, err) != nil {
			return 0, noFallback, "", err
		}
		return 0, fallbackFile, "the source device could not serve the file directly: " + err.Error(), err
	}
	port := strconv.Itoa(int(served.GetPort()))
	addresses := make([]string, 0, len(served.GetAddresses()))
	for _, ip := range served.GetAddresses() {
		addresses = append(addresses, net.JoinHostPort(ip, port))
	}
	result, err := r.agents.PullTransfer(ctx, r.target, &agentv1.PullTransfer{
		TransferId: id, Addresses: addresses, Path: dst, Meta: meta,
		DialTimeoutMs: int32(r.dialTimeout / time.Millisecond),
	}, progress)
	if err != nil || result.GetError() != "" {
		// Close the source's listener now rather than at its idle timeout;
		// on a cancel this is also what breaks the target's read.
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		r.agents.StopServeTransfer(stopCtx, r.source, id)
		cancel()
	}
	if err != nil {
		return 0, noFallback, "", err
	}
	if message := result.GetError(); message != "" {
		if result.GetNotStarted() && result.GetAddress() == "" {
			reason := "the target device could not reach the source device directly: " + message
			return 0, fallbackAll, reason, errcode.New(errcode.PeerUnreachable, reason)
		}
		if result.GetNotStarted() {
			// Connected, but broke before the first byte: retry this file
			// through the master, keep the direct path for the rest.
			return 0, fallbackFile, "the direct transfer broke before any data arrived: " + message, &agentstream.RemoteError{Message: message}
		}
		return result.GetBytes(), noFallback, "", &agentstream.RemoteError{Message: message}
	}
	return result.GetBytes(), noFallback, "", nil
}

// masterFile joins a download from the source to an upload to the target
// inside the master. The pipes are unbuffered, so the slower device sets the
// pace and memory use stays flat whatever the file size.
func (r *fileOpRunner) masterFile(ctx context.Context, src, dst string, meta *agentv1.FileMeta, progress func(int64)) (int64, error) {
	down, err := r.devices.startDownload(ctx, r.source, src, 0, 0)
	if err != nil {
		return 0, err
	}
	up, err := r.devices.beginTransfer(ctx, r.target, &agentv1.FileTransfer{
		Direction: agentv1.FileTransferDirection_FILE_TRANSFER_DIRECTION_UPLOAD,
		Path:      dst,
		Meta:      meta,
	})
	if err != nil {
		_ = down.reader.CloseWithError(err)
		return 0, err
	}

	abort := func(cause error) {
		_ = down.reader.CloseWithError(cause)
		_ = up.writer.CloseWithError(cause)
	}
	stalled := errcode.New(errcode.TransferTimeout, fmt.Sprintf("no data moved for %s", r.idle))
	watchdog := time.AfterFunc(r.idle, func() { abort(stalled) })
	defer watchdog.Stop()
	writer := &progressWriter{writer: up.writer, onWrite: func(total int64) {
		watchdog.Reset(r.idle)
		progress(total)
	}}

	copied := make(chan error, 1)
	go routine.SafeWrap(func() {
		copyErr := errors.New("copy stopped unexpectedly")
		defer func() { copied <- copyErr }()
		_, copyErr = io.Copy(writer, down.reader)
		// nil closes normally: the target sees the end of the file.
		_ = up.writer.CloseWithError(copyErr)
		if copyErr != nil {
			// Unblock the source, which may still be sending.
			_ = down.reader.CloseWithError(copyErr)
		}
	})

	var copyErr error
	select {
	case copyErr = <-copied:
	case <-ctx.Done():
		abort(ctx.Err())
		<-copied
		return writer.total, ctx.Err()
	}
	watchdog.Stop()

	upErr := waitTransfer(ctx, up)
	downErr := waitTransfer(ctx, down)
	switch {
	case ctx.Err() != nil:
		return writer.total, ctx.Err()
	case downErr != nil:
		return writer.total, fmt.Errorf("reading on the source device: %w", downErr)
	case upErr != nil:
		return writer.total, fmt.Errorf("writing on the target device: %w", upErr)
	case copyErr != nil:
		return writer.total, copyErr
	}
	return writer.total, nil
}

// waitTransfer waits for a device's result for one transfer, or ctx.
func waitTransfer(ctx context.Context, tr *transfer) error {
	select {
	case <-tr.done:
		return tr.wait()
	case <-ctx.Done():
		return ctx.Err()
	}
}

type progressWriter struct {
	writer  io.Writer
	total   int64
	onWrite func(int64)
}

func (w *progressWriter) Write(p []byte) (int, error) {
	n, err := w.writer.Write(p)
	w.total += int64(n)
	if n > 0 && w.onWrite != nil {
		w.onWrite(w.total)
	}
	return n, err
}
