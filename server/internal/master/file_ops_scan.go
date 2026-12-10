package master

import (
	"context"
	"fmt"
	"github.com/ss497254/gloski/internal/errcode"
	"path"

	"github.com/ss497254/gloski/internal/files"
)

// Planning a file operation: resolving each item's target name on the
// destination (conflicts included) and walking source folders into
// copy steps, so totals are known before any byte moves.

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

// failStep settles one step's error: a stop signal abandons the item and is
