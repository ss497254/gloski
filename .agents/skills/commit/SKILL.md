---
name: commit
description: Commit finished Gloski work to main the way the owner wants it. Use when asked to commit, or when a piece of work is complete and the owner has asked for commits.
---

# Commit

Commit only when the owner asked for it. Never push unless asked.

## Rules

- Commit straight to `main`. No feature branches, pull requests or force-pushes.
- One commit per piece of work; unrelated changes go in separate commits.
- `main` must build after every commit.
- The docs are part of the change. Go through the documentation checklist in
  `CONTRIBUTING.md` (HTTP API, data model, glossary, where-to-change-what,
  frontend) and update `AGENTS.md` when a decision, a preference or the
  project state changed.

## Steps

1. Run the `verify` skill, and the `live-test` skill if the change touches
   transport, lifecycle, jobs, files or the terminal.
2. Run the `review-changes` skill and fix every High finding.
3. Commit exactly the paths of this change:

   ```bash
   scripts/commit-only.sh "type: short description" path/one.go path/two.tsx
   ```

   The git index is shared by every agent working in this checkout. A bare
   `git add -A` or `git commit` can sweep in another agent's staged work, so do
   not use them. `commit-only.sh` also accepts deleted and new files.
4. Message format: `type: short description`, then optional `- detail` lines.
   Types: `feat`, `fix`, `refactor`, `docs`, `style`, `test`, `chore`. A scope
   is fine: `fix(terminal): ...`.

## The pre-commit hook

When enabled (`scripts/install-git-hooks.sh`, once per clone) the hook runs
`scripts/review-checks.sh` on the committed paths and then a reviewer agent,
and refuses the commit on a failed check or `VERDICT: BLOCK`. It can take
several minutes; let it finish. `GLOSKI_SKIP_REVIEW=1` bypasses it for a real
emergency only, and you must tell the owner why you used it.
