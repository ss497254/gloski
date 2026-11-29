# Agent skills

Step-by-step procedures for coding agents working on Gloski, in the open
[Agent Skills](https://agentskills.io) format: one folder per skill, with a
`SKILL.md` that starts with `name` and `description`.

This folder is the only copy. Each harness finds it without duplication:

| Harness | How it finds the skills |
|---|---|
| OpenCode, Codex and others that follow the convention | reads `.agents/skills/` directly |
| Claude Code | `.claude/skills` is a symlink to this folder |
| Anything else | `AGENTS.md` lists the skills; open the `SKILL.md` and follow it |

Rules for this folder:

- Project facts and owner preferences stay in `AGENTS.md` and `docs/`. A skill
  is a procedure; it links to those files instead of repeating them.
- Anything a skill runs is a script under `scripts/` or a `make` target, so it
  works the same from any harness and by hand.
- Harness-specific files (`.claude/agents/`, `.opencode/agents/`,
  `.opencode/commands/`) are thin pointers to a skill. Do not put rules in them.
- Keep a skill short. Add a step when its absence caused a real mistake.
