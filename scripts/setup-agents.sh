#!/bin/sh
# Wire the committed .agents/ sources into the harnesses on this machine.
#
# Everything under .agents/ is committed and harness-neutral. This script only
# creates the local, gitignored pointers a harness needs (CLAUDE.md, .claude/,
# .opencode/) so it is safe to re-run and never overwrites your files.
set -eu

cd "$(dirname "$0")/.."

created=0

# link <target> <path>
link() {
	target=$1
	path=$2
	if [ -L "$path" ] && [ "$(readlink "$path")" = "$target" ]; then
		return 0
	fi
	if [ -e "$path" ] || [ -L "$path" ]; then
		echo "setup-agents: $path already exists, left untouched" >&2
		return 0
	fi
	mkdir -p "$(dirname "$path")"
	ln -s "$target" "$path"
	echo "setup-agents: linked $path -> $target"
	created=$((created + 1))
}

# write_if_missing <path>  (reads the body from stdin)
write_if_missing() {
	path=$1
	if [ -e "$path" ] || [ -L "$path" ]; then
		echo "setup-agents: $path already exists, left untouched" >&2
		# drain stdin so callers can keep their heredoc
		cat >/dev/null
		return 0
	fi
	mkdir -p "$(dirname "$path")"
	cat > "$path"
	echo "setup-agents: wrote $path"
	created=$((created + 1))
}

# OpenCode discovers .agents/skills/ itself; it needs a local commands
# directory and can use an optional read-only reviewer subagent.
link ../.agents/commands .opencode/commands

write_if_missing .opencode/agents/reviewer.md <<'EOF'
---
description: Read-only reviewer for Gloski changes; checks the recurring project rules before a commit
mode: subagent
permissions:
  - action: edit
    resource: "*"
    effect: deny
  - action: subagent
    resource: "*"
    effect: deny
---

You review the current uncommitted changes in this repository. You never edit
files, commit, push, or otherwise modify the working tree.

Read `.agents/skills/review-changes/SKILL.md` and follow it exactly. It names
the files to read, the checks to run, the checklist to apply
(`.agents/skills/review-changes/checklist.md`) and the report format, which
ends with one `VERDICT:` line that the pre-commit hook parses.
EOF

# Claude Code needs local skills/commands symlinks, a reviewer pointer and a
# CLAUDE.md that imports the neutral AGENTS.md.
link ../.agents/skills .claude/skills
link ../.agents/commands .claude/commands

write_if_missing .claude/agents/reviewer.md <<'EOF'
---
name: reviewer
description: Read-only reviewer for Gloski changes; checks the recurring project rules before a commit
tools: Read, Grep, Glob, Bash
---

You review the current uncommitted changes in this repository. You never edit
files, commit, push, or otherwise modify the working tree.

Read `.agents/skills/review-changes/SKILL.md` and follow it exactly. It names
the files to read, the checks to run, the checklist to apply
(`.agents/skills/review-changes/checklist.md`) and the report format, which
ends with one `VERDICT:` line that the pre-commit hook parses.
EOF

write_if_missing CLAUDE.md <<'EOF'
@AGENTS.md
EOF

if [ "$created" -eq 0 ]; then
	echo "setup-agents: local harness wiring already in place"
else
	echo "setup-agents: created $created item(s)"
fi
