---
name: review-changes
description: Review uncommitted Gloski changes against the project's recurring rules and end with a PASS, COMMENT or BLOCK verdict. Use before every commit, when asked to review the working tree, and as the body of the read-only reviewer subagent.
---

# Review uncommitted changes

A review is read-only. Never edit files, format, commit or push while
reviewing, and never turn a review into a commit.

If your harness has subagents, run this as the `reviewer` subagent so the
review is not anchored on the work that produced the change. Give it the diff,
not your conclusion.

## Steps

1. Read `AGENTS.md` and `CONTRIBUTING.md`.
2. See the change: `git status --short`, `git diff --stat`, `git diff`,
   `git diff --cached`. Read new untracked files directly.
3. Run `scripts/review-checks.sh` and include its result.
4. Apply every rule in [checklist.md](checklist.md), including its list of
   things that are known, accepted and must not be reported.
5. Report findings in severity order, each with `path:line` and a short fix.
   If there are none, say what you checked. Do not restate the diff.
6. End with exactly one final line and nothing after it:
   - `VERDICT: BLOCK` if there is a High finding,
   - `VERDICT: COMMENT` for Medium or Low findings only,
   - `VERDICT: PASS` if there are none.

The pre-commit hook (`scripts/hooks/pre-commit`) parses that last line.

## After the review

Fix High findings before committing. When the same kind of mistake shows up a
second time, add a rule to `checklist.md` instead of relying on memory.
