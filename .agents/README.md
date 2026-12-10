# Shared agent instructions

Procedures and shortcuts for coding agents working on Gloski. Everything in
this folder is harness-neutral and committed. Harness-specific wiring is local
and is deliberately not committed. After cloning, run `scripts/setup-agents.sh`
once to create the pointers below; it is idempotent and never overwrites
existing files.
| Committed source | What it holds | Local wiring (`scripts/setup-agents.sh`) |
|---|---|---|
| `AGENTS.md`, `docs/` | Project facts and owner preferences | `CLAUDE.md` can be a one-line `@AGENTS.md` import for Claude Code; OpenCode reads `AGENTS.md` directly |
| `skills/<id>/SKILL.md` | Step-by-step procedures | OpenCode discovers `.agents/skills/` natively; another harness can symlink it from its own skills directory |
| `commands/<name>.md` | Slash-command prompts | A harness can symlink its commands directory to `.agents/commands/` if it has one |
| `skills/review-changes/SKILL.md` | The review procedure | A harness can define a local read-only reviewer that follows this skill; the pre-commit hook passes the skill path in its prompt |

Skills use the open [Agent Skills](https://agentskills.io) format: one folder
per skill, with a `SKILL.md` that starts with `name` and `description`. A
harness that does not load skills by itself can be told to open the `SKILL.md`
and follow it; `AGENTS.md` lists them all.

Rules for this folder:

- Do not commit harness-specific files (`CLAUDE.md`, `.claude/`, `.opencode/`).
  They stay on each machine and only wire up the sources committed here.
- Keep a loose `*.md` file **out** of `skills/`. OpenCode registers any
  root-level Markdown file there as a skill, so this README sits one level up.
- Project facts and owner preferences stay in `AGENTS.md` and `docs/`. A skill
  is a procedure; it links to those files instead of repeating them.
- Anything a skill runs is a script under `scripts/` or a `make` target, so it
  works the same from any harness and by hand.
- Keep local agent and command definitions thin: they point at a skill rather
  than repeating its rules. If a reviewer has a body, keep its copies identical
  and put harness-only settings (permissions, tool lists) in frontmatter.
- `agent:` in a command's frontmatter is harness-specific; do not put it in a
  committed command. The pre-commit hook also avoids selecting a named agent.
- Keep a skill short. Add a step when its absence caused a real mistake.

The pre-commit hook picks a reviewer with `GLOSKI_REVIEWER`. It pins no
model by default — the harness's configured default model runs. Set
`GLOSKI_REVIEW_MODEL=provider/model` to pin a specific one, for example when
the configured default is quota-limited. `GLOSKI_SKIP_REVIEW=1` skips only
the agent, not the mechanical checks, and must be disclosed.

## Check the wiring

Run `scripts/setup-agents.sh` first, then OpenCode reloads these files on save;
`/reload` forces a full refresh. From a server rooted at this repo,
`opencode api get /api/skill`, `/api/command` and `/api/agent` show what it
actually loaded: every skill and the five commands should be there. An agent is
optional and local to the harness.
