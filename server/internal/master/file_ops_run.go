package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/proto/agentv1"
)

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
