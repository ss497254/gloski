package master

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/proto/agentv1"
)

// Executing a planned file operation item by item: creating folders,
// transferring files, applying folder metadata, and cleaning up
// partial copies when an item is abandoned mid-flight.

// the item and the copy continues with the next step.
func (r *fileOpRunner) failStep(ctx context.Context, plan *itemPlan, building bool, root, src string, err error) error {
	if stop := stopping(ctx, err); stop != nil {
		r.abandon(plan, building, root, stop)
		return stop
	}
	if err != nil {
		r.problem(plan, src, err)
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
		dst := step.destIn(root)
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
		if stop := r.failStep(ctx, plan, building, root, step.src, err); stop != nil {
			return stop
		}
	}

	// Folder modes and times last, deepest first: writing children changes a
	// folder's time, and a read-only folder could not receive them.
	for i := len(folders) - 1; i >= 0; i-- {
		step := folders[i]
		dst := step.destIn(root)
		err := r.fileOp(ctx, r.target, &agentv1.FileRequest{
			Op: agentv1.FileOp_FILE_OP_SET_META, Path: dst,
			Meta: &agentv1.FileMeta{Mode: uint32(step.mode), ModTimeUnixNano: step.modTime.UnixNano()},
		})
		if stop := r.failStep(ctx, plan, building, root, step.src, err); stop != nil {
			return stop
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
