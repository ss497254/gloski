# Gloski: notes for coding agents

This file is the project's shared memory. Any agent (Claude Code, opencode, or
another) should read it before working and update it when a decision, preference
or piece of project state changes. Keep project knowledge here or in `docs/`,
not in a tool's private memory.

## What Gloski is

A homelab "control tower". One `gloski` master serves the dashboard and API; a
stateless `gloski-agent` runs on each device and holds one bidirectional gRPC
stream to the master. Through it you run jobs, open terminals, browse and
transfer files, and view processes and stats on every device.

- Backend: Go 1.26+, module `github.com/ss497254/gloski`, in `server/`.
  Binaries: `cmd/gloski` (master) and `cmd/gloski-agent`.
- Protocol: `server/proto/agentv1/agent.proto`, generated code is checked in.
  The master's own device uses a unix socket (`<data_dir>/agent.sock`); remote
  agents use h2c on port 9090.
- Master state: SQLite through `modernc.org/sqlite`. Pragmas must be written as
  `_pragma=name(value)` in the DSN or they are silently ignored.
- Frontend: React 19, TypeScript, Vite (dev port 3000), Tailwind v4, shadcn,
  xterm.js, managed with Bun, in `web/`.
- Remote agents are installed over SSH (`server/internal/provisioning`) and
  found through Tailscale.

Deeper reading: `docs/architecture.md`, `docs/tower.md`, `docs/backend.md`,
`docs/frontend.md`, `CONTRIBUTING.md`. Unimplemented plans, roadmaps, and
external reference sourcebooks (e.g. SMDWin, Beszel, Termix, Gripen notes)
are kept locally in `docs/wip/` (gitignored) so `docs/` only documents what is
built.

## Owner's priorities and preferences

These came from the owner directly. Follow them unless told otherwise.

- **Reliability comes first.** The pain to remove is "I want to do a task and
  the agent is dead, or some random issue blocks me". Things must work, and when
  they cannot, the reason must be stated plainly.
- **Security is not a concern for now.** The project is internal and not public.
  Do not propose or prioritise hardening unprompted, and watch for existing
  protections that block legitimate use. Do not remove existing protections
  without asking.
- **Commit straight to `main`.** No per-feature or per-batch branches. Do not
  push unless asked.
- **Installing agents under `/tmp` is deliberate.** Agents are installed and
  deleted often while the code changes. Do not flag it as a defect or push
  systemd; the owner will move to systemd when ready.
- **Keep it simple.** The owner pushed back when a plan grew a mechanism per
  failure case. Prefer one general repair (restart, reinstall) over many
  special ones, and leave rare cases out until they actually happen.
- **The owner wants decisions made, not menus.** When a design question comes
  up, pick the simplest approach that covers the failure cases, explain it
  briefly and build it ("use your brain"). Ask only when the answer cannot be
  worked out.
- **The master owns the agent lifecycle.** Not the device and not the agent:
  devices differ and may lack systemd or cron. The master installs, starts,
  restarts and updates agents over SSH; an incompatible agent just exits and
  the master runs the right one.
- **Agents are never installed by hand.** Every device is deployed from the
  dashboard. Do not add manual install paths.
- **No SSH fallback for actions.** If an agent is down the master should revive
  it, not run the task over SSH instead.
- **No offline alerts** for now.
- The owner likes to settle design through short question-and-answer rounds
  before a large build, and wants a written plan first.

## Product goals

Current scope is focused on these goals (more will be added over time):

Core:
1. Easy terminal access for each device.
2. View / edit / upload / download files from devices.
3. Run tasks / services / containers reliably.
4. Read device status (CPU, disk, RAM, network, processes, etc.).

Optional:
1. Port forwarding between any devices (`A → B`, `C → A`, `D → A`).
2. Tunnels / tunneling.
3. Read logs.
4. Simple VSCode-like file editor.

Current gap analysis and open design questions for unbuilt/partial goals live
in `docs/wip/goals.md`.

## Deployment context

- The dashboard sits behind a reverse proxy with HTTP basic auth. The master
  listens on localhost only. `GLOSKI_API_KEY` is unset.
- Fleet: x86 servers and mini PCs, Raspberry Pi and other ARM boards, VMs and
  LXC containers, NAS appliances. Agents run as a mix of root and normal users.
- The master binds the agent port on every local unicast address (the set
  `ip addr` shows), including Tailscale, LAN and bridge addresses, and binds
  new addresses if they appear later. `agent_grpc_url` is the explicit override
  for the address agents dial; otherwise Tailscale DNS is preferred when the
  `tailscale0` interface exists. A deploy is refused if neither yields a usable
  address.
- Tailscale SSH authenticates deployment without SSH keys: `x/crypto/ssh` tries
  "none" auth first and the tailnet accepts it. Keys remain a fallback for
  devices without Tailscale SSH. This is the rescue path when an agent is down
  and no key is configured; never add a separate SSH fallback for tasks.
- Workloads: long-running jobs, scheduled jobs, the same command on many
  devices, and quick one-off commands.
- The master rejects cross-origin writes and WebSocket handshakes
  (`httpapi.SameOrigin`). Behind a proxy that does not forward `Host` this can
  return 403; add the origin under Settings, Allowed origins (or `*` to turn the
  check off). `GLOSKI_ALLOWED_ORIGINS` still works but pins the setting.

## Current state (2026-12-09)

`main` has local commits not yet pushed to `origin/main`.

The master is now one self-contained binary (2026-12-02, committed in
`10ba8e6`).
`server/internal/webui` embeds the built dashboard; `make build` builds the
frontend first, copies it to `server/internal/webui/dist` (gitignored except
`.gitkeep`) and then compiles `bin/gloski`, so a copied binary serves the
dashboard with no `web/dist` beside it. A disk dashboard is used only when
`master.web_dir` (or `GLOSKI_MASTER_WEB_DIR`) is set explicitly. The default
data directory is `./data`, resolved to an absolute path at startup, and
`config.Load` reads `<data_dir>/config.json` automatically when it exists.
`gloski setup` is an optional interactive wizard that writes that file;
`gloski service install [-now]` and `gloski service uninstall` manage a systemd
user unit. `-data`, `-host` and `-port` override the file and environment.
Settings now exposes `agent_grpc_url` live (persisted in `tower_settings`) and
shows the listen address, data directory, config file, local-agent state and
embedded-dashboard source read-only. `make start` builds and runs the binary on
port 1234 with `./data`, using `data/master.pid`; `make stop` stops that PID.

The docs map is written: design pages for behaviour, flow and architecture
(architecture, backend, frontend, tower, glossary, HTTP API, data model,
responsive design, SDK), with source paths, symbols and tunables kept in
`implementation-notes.md`, plus where-to-change-what and a `CONTRIBUTING.md`
that matches the main-only workflow. The files service is split by operation,
agent file handling lives in `agent_files.go`, and delete and rename share one
protected-path tree check: both refuse a protected root and anything below it,
except under `/tmp`.

File contents no longer travel on the gRPC stream. A download or upload sends a
`FileTransfer` with a one-time id, and the agent makes one HTTP request to
`/agent/transfer/{id}` on the same agent port (unix socket for the local agent).
Incompatible `ProtocolVersion` agents are refused and reinstalled by the
lifecycle. Listing, stat, rename, delete and the editor's small text reads stay
on gRPC.

Job output is one file per job under `<data_dir>/job-logs/` (not in the
database, not backed up; built 2026-12-03), capped at 10 MB
each, and a daily maintenance pass runs job/check/metric
pruning plus nightly SQLite + join-token backups (`<data_dir>/backups/`). A
backup can be restored offline with `gloski -restore <snapshot>`; a lock on
`<data_dir>/master.lock` refuses restore while the master runs. The master's
long-lived goroutines use `internal/routine.SafeWrap`, which logs and contains
a panic instead of taking down the process.
Master-managed scripts (`task` with optional `schedule`, and `service` with
backoff and crash-loop protection) are in (`server/internal/scripts/`, `/scripts`),
along with live job-log WebSocket deltas (`job.log`), tail-first HTTP log
pagination, and plain offline reasons (`offline_since`, `offline_reason`).

Hot paths were trimmed on 2026-11-29. Heartbeats only touch
memory on the master: `fleet.Registry` keeps live stats in memory only and
writes `last_seen` on disconnect and when the master stops. Since 2026-12-03
metric samples and check results are in memory too, and
migration 3 dropped their tables. The agent reads host stats once per heartbeat (no background
collector) and gathers job output into chunks of up to 32 KB or 100 ms. The
process list reads one `/proc` file per process and fills owner and command
only for the rows returned.

The master-owned agent lifecycle is built (`7b936a3`), and the protocol changes
from `7f86d0a` and `ab0abad` are in. A stale agent is refused as incompatible
and the master installs its own build over it. The schema has a baseline
migration (v1), v2 for `deployments.connect_diag`, v3 that drops the
fast-changing tables (2026-12-03) and v4 that drops the disconnect policy and
detached columns.

Agents die without the master (2026-12-03, committed in `10ba8e6` and
live-tested).
An agent that cannot reach the master for longer than the grace period (tower
setting `agent_grace`, default 300 s, 60 s minimum, env
`GLOSKI_MASTER_AGENT_GRACE`) stops every job, service and terminal it started
and exits; the clock also runs from agent start. Every process is an ordinary
child of the agent (`internal/agent/agent_lifetime.go`); detached services,
their adoption, the per-device and per-script disconnect policy and
`kill_on_agent_exit` are gone. The master sends the grace in the registration
reply and pushes it with `PolicyUpdate` when it changes. Services no longer
block an agent upgrade; a service whose job was abandoned is restarted by the
reconciler whatever its restart policy. The install script stops services left
running by protocol 1 agents once, in its replace phase.

Web-first settings, health checks and error codes (2026-12-03, slim-master
batch 4, committed in `10ba8e6` and live-tested). The config file keeps only startup
fields (`data_dir`, `host`, `port`, `master.agent_grpc_port`, `master.web_dir`,
`master.local_agent`, `api_key`, `jwt_public_key_file`); `gloski setup` writes
only those. Every live setting, now including `heartbeat_interval`,
`ssh_key_file`, `allowed_origins` and `probes`, is edited on Settings and kept
in `tower_settings`. A live setting still set in an old config file (to a
non-default value) or a `GLOSKI_` variable is pinned (`internal/config/pins.go`):
shown read-only with its source and refused by `PATCH` with code
`setting_pinned`. Known failures carry a snake_case `code`
(`internal/errcode`) in the API error body, on the `api` line and span, and as
a `/logs` filter. `/health` adds a `Network & SSH` self-test section
(Tailscale, agent URL is local, SSH key) and an on-demand SSH access check per
deployed device (`/api/health/access`); lines carry `code`, `severity`,
`advice` and `depends_on`, and a failed parent hides its children.
`deployments.agent_port` is unused (kept, written as 0).

Remote agents now reach the master on every local unicast address: one listener
per address, with a 15 s loop that binds interfaces appearing later (Tailscale
is the common case). The advertised URL follows one rule: `agent_grpc_url`, else
Tailscale DNS when `tailscale0` exists (interface IP if the tailnet API is
unavailable), else the deploy is refused. Never
loopback. A deploy that installs but never connects stores a JSON bundle in
`deployments.connect_diag` (`master_url`, `agent_alive`, `dial_error`,
`log_tail`, or `collect_error`) and shows it on `/health` and in the deploy
dialog. A failed collection keeps the previous good bundle.

Services polish (2026-12-10). Managed-service Start/Restart now record
desired state while a device is offline and the reconciler acts on reconnect
(Stop already worked that way); `/scripts` shows backoff retry countdowns,
failure counts, started times, and an Attention filter/banner for
crash-loop and backing-off targets. The device Services tab covers only the
agent user's units (`systemctl --user` on the agent as host-tool kind
`user-service`, no protocol change); the System scope and its routes were
removed the same day (too many units to scan). Plan and live evidence
in `docs/wip/services-improvement-plan.md`. Managed services can also carry
a separate healthcheck script (exit 0 = healthy, checked on the device every
interval; repeated failures restart the service unless its policy is
`never`), and both scripts are edited in a proper code editor in the script
dialog; see `docs/wip/script-health-plan.md`.

Kubernetes-style health (2026-12-10, `docs/wip/kubernetes-style-health-plan.md`):
every health row now carries a reason code, a since-when and a working
action button (`healthAction` in `server/internal/master/health_action.go`,
rendered by the shared `HealthActionButton`) instead of advice prose pointing
at another page — dashboard issues, check-matrix blocks, master self-test
lines, the first failing diagnosis step and SSH-access lines all set one. Device Overview gained
Kubernetes-describe cards: Conditions (`GET /api/devices/{id}/conditions`,
cached facts only), Top processes (existing processes endpoint; Kill
re-verifies pid+name+user then runs `kill <pid>` as a job) and an Events
timeline (`GET /api/devices/{id}/events`, aggregated from actions/jobs/
deployments/checks). Services and Containers rows expand to detail, offer
state-appropriate buttons, and have Logs (agent host-tool `logs` op:
`journalctl --user -n 500` / `podman logs --tail 500`, capped; no proto
change); script targets keep `last_job_id` (migration 7) so last-run logs stay
linked. Fleet probes are first-class: `GET /api/health/probes` +
`POST /api/health/probes/run`, a Probes section on Health with Run now, a
structured probes editor in Settings (JSON textarea kept only as fallback for
unparseable values), and probe_run actions on failing matrix blocks. Device
lists/cards show a wanted-vs-actual agent line; charts show their warn
thresholds. Verified live (kill via browser, offline Diagnose from Health,
probe run-now from the matrix; `ui-check` 26/26).

Readability pass batch 8 (2026-12-10, `docs/wip/code-quality-plan.md`): behaviour-preserving
except two display consistencies (file sizes via the one `formatBytes`, so
"1.0 KB" is now "1 KB" and >1 TB files show TB; file dates via one
`formatRelativeTime`). Dead code removed on both stacks (frontend SDK surface:
middleware chain, verb wrappers, dead resources including the stats WebSocket;
Go: `checks.ParseOutput`, jobs wrappers, unused helpers/fields). Duplication
collapsed (auth precedence, status/badge maps, `database.RowScanner`/
`Placeholders`, `agentdist.Quote`/`FileSHA256`, script-target handler tails,
fleet `withChange`, dashboard issue builder, lifecycle/agentstream helpers).
Large files split along existing seams (`Tower.New` → `wiring.go`, collector
by subsystem, config by concern, agentstream connect/reconcile, fleet
deployments/token, lifecycle install, file-ops scan/copy). Naming aligned:
`fleetSvc`→`registry`, `sc`→`script`, jobs receiver `t`→`s`, agent receiver
`w`→`rt`, `terms`→`terminals`, files `lib/paths.ts`, `hooks/drag-and-drop.ts`,
`hooks/useFileOpSync.ts`, `shared/lib/device-client.ts`. Verified: full Go and
web suites, lint, `make build`, live scratch master (jobs/files/scripts/
offline reason), `ui-check` 26/26. Deferred: terminal Page/Drawer hook dedup
and the shared SSH-access chain (see the plan).

Performance pass batch 9 (2026-12-10, same plan file): gzip for assets/JSON in
`httpapi.Gzip` (vendor chunk 765KB → 246KB on the wire live); entry preloads cut
from ~6.7MB/8 chunks to one 748KB vendor chunk (feature manual chunks removed,
drawer/editor/dialog lazy, MetricsChart out of the barrel, Vite preload helper
pinned to `vendor`); fleet stats cadence split (2s per-device viewers, 5s
fleet-wide); trace-body describing budgeted; JobsContext split into
data/selection/actions + memoized rows/cards; Overview series memoized;
terminal fit rAF-coalesced; logs live refresh uses a new `after` delta cursor
(server + client) with a 5,000-entry cap; background loops read targeted SQL
(service/due scripts, batched reconciler job fetch, failed deployments) instead
of full listings; migration 6 query indexes (+ logstore source/level indexes);
job-log append locks striped by job; quick_check successes cached 5 min;
agent terminal replay is a ring buffer (no per-read memmove), job flush sends
outside `j.mu` behind a single-flusher guard at 128KB chunks, transfers share
one keep-alive client with idle deadlines and pooled 256KB copy buffers, peer
pulls remember the working address, process list cached 750ms, collector
micro-cache (hostname, meminfo switch, disk TTL 30s, operstate TTL 60s),
watchMaster blocks on a signal while connected. Verified: full Go/web suites,
review-checks, `make build`, live flood job + logs cursor + byte-identical
200KB up/down + gzip measurements, `ui-check` 26/26 (no `-race`: no C compiler
here). Deferred: files-list virtualization, TowerContext split, history delta
polling (see the plan).

Binary size and RAM pass batch 10 (2026-12-10, same plan file): master binary
86.7MB → 39.7MB via `-s -w` stripping, agent builds stored gzipped in the embed
(`agentdist` decompresses on install, caches only SHA-256 hashes — it previously
retained all three architectures decompressed in RAM after the first tower-info
call), and frontend assets over 64KB stored gzipped in the embed (17MB → 4.4MB,
served stored-or-decompressed by `spa.go`). Master GC target set to 50% unless
`GOGC` is set. Verified live: embedded asset serving byte-identical both ways,
SSH deploy from the gzipped build comes online, full suites + ui-check 26/26.

Local plans and roadmaps (when present) live in `docs/wip/` and are not
committed:
- `slim-master-plan.md` (approved 2026-12-03: slim database, agents that exit
  without the master, web-first settings, file explorer copy/move; batches 1-3
  of 7 are built and live-tested (job output to files; in-memory
  metrics/checks/stats; agents that exit after the grace and are revived over
  SSH, protocol 2, migration 4); batch 4, web settings, health checks and error
  codes, is built and live-tested; batch 5, file copy/move on one device
  (`POST .../files/copy`, clipboard, conflict dialog, drag to move), is built
  and live-tested; batches 6 (copy between devices through the master, as a
  background file operation with `/api/file-ops`, transfers panel and split
  view) and 7 (direct device-to-device with fallback, `direct_transfers`
  setting) are built and live-tested (API and browser; the fallback is covered
  by unit tests only, because this container cannot isolate a network); the
  whole plan is built and committed in `10ba8e6` and `05d1757`)
- `kubernetes-style-health-plan.md` (built 2026-12-10: health actions first,
  processes with a Kill button, service/container logs as tail snapshot +
  refresh; borrows Kubernetes' conditions / describe+events /
  desired-vs-actual model so every health row carries reason + since + a
  working action button; all five batches built and live-tested)
- `code-quality-plan.md` (Batches 1–5 are done; batch 6, the lint gate, is parked because `golangci-lint` is not installed here; batch 7, a behavior-preserving readability pass, is built and verified: six large Go files split, duplicated settings/formatters/helpers merged, SettingsPage split into a hook and cards, docs and tests green, 26/26 UI checks pass)
- `roadmap.md` (step 1 remaining items, then steps 2–4)
- `reliability-plan.md` (master-owned agent lifecycle and test SSH server notes)
- `bug-backlog-plan.md` (value-rated defects; batches 1–4 committed in `8a4ff79`, batch 5 parked)
- `gloski-vs-pocketbase.md` (design comparison: keep our architecture, borrow only crash containment and a restore path)
- `file-explorer-plan.md` (approved 2026-12-03; batch 1, the pane refactor,
  is built and live-tested 2026-12-09: the split view is a full second
  explorer, Tab/F5/F6 between panes, unified drag modes, and the last folder
  per pane and device remembered in memory across tab/device switches; the
  owner then chose (2026-12-09) to also add Finder-style Miller columns as a
  third view mode per pane, keeping the split toggle; batch 2 (column
  headers, keyboard completion, hidden-files toggle, scroll memory) is also
  built and live-tested 2026-12-09; batches 3-4 remain (typed path bar and
  subfolder search, details and chmod/chown), plus proposed archives+trash
  and thumbnails/media/Places batches from the 2026-12-09 research pass;
  ideas borrowed from Cockpit Files, File Browser, WinSCP and Cloud Commander)

Known gaps not covered by either plan:

- The dashboard's master client does not send the API key.
- Device identity is still keyed by name; a machine-id guard only blocks
  duplicates.
- Event-counting API scenarios (G6 in `bug-backlog-plan.md`) are not built; it
  is a regression guard with no current defect, so add it only if a broadcast
  bug appears.

## Working on the code

```bash
make build            # master (agents for 3 architectures embedded) and frontend
make proto            # regenerate server/proto/agentv1/*.pb.go
cd server && go test ./...
cd server && go test -race ./internal/...
cd web && bun run type-check && bun run test && bun run build
make ui-check         # after `make build`: every page at desktop and phone size in headless Chromium
```

Run `gofmt` on changed Go files. Verify changes against a live master and agent,
not only unit tests; the earlier batches found real bugs that way.

Before committing, run the `review-changes` skill (or `scripts/review-checks.sh`
alone for the mechanical part). Its checklist,
`.agents/skills/review-changes/checklist.md`, holds the recurring rules above;
fix High findings before committing. When a mistake recurs, add it to that
checklist instead of relying on memory. A `pre-commit` hook in `scripts/hooks/`
enforces this: it runs the mechanical checks and then a review with whichever
harness is installed (OpenCode first, then Claude Code;
`GLOSKI_REVIEWER=opencode|claude|none` picks one; no model is pinned unless
`GLOSKI_REVIEW_MODEL` is set), and blocks on a failed check
or `VERDICT: BLOCK`. Enable it per clone with `scripts/install-git-hooks.sh`.

### Skills

Procedures for the recurring kinds of work are in `.agents/skills/`, one folder
per skill, in the open Agent Skills format. Slash commands are in
`.agents/commands/`. These two folders and this file are the only committed
agent instructions: harness-specific files (`CLAUDE.md`, `.claude/`,
`.opencode/`) stay local and are not committed. OpenCode reads
`.agents/skills/` natively; another harness can point at the same folders. A
local read-only reviewer agent can be a thin pointer to the `review-changes`
skill, but the pre-commit hook does not require one. See `.agents/README.md`
for the full map. Run `scripts/setup-agents.sh` after cloning to create the
local pointers; it is idempotent and never overwrites your files. If your
harness does not load skills by itself, open the
`SKILL.md` and follow it. Keep project facts in this file and `docs/`; a skill
is only the steps.

| Skill | Use it when |
|---|---|
| `verify` | you changed code and need the build, test and format checks |
| `live-test` | the change touches transport, lifecycle, jobs, files, terminal or deploy |
| `review-changes` | before every commit |
| `commit` | the owner asked for a commit |
| `trace-request` | an action failed, hung or did nothing and you need the logs for it |
| `change-protocol` | editing `agent.proto` or adding a master-to-agent command |
| `add-endpoint` | adding or changing an HTTP route and its dashboard client |
| `change-schema` | adding a numbered SQLite migration |
| `change-ui` | adding or changing a page, component or shadcn primitive |
| `ui-test` | you need to see or operate the dashboard in a real browser |
| `fix-bug` | something is broken, flaky or hanging |
| `plan-feature` | a larger change needs a design and a written plan first |
| `wrap-up` | finishing a task or session, so the next agent can continue |

Anything a skill runs is a script in `scripts/` or a `make` target, so it works
from any harness and by hand. When a procedure changes, change the skill.

A generic copy of `ui-test` also lives globally in `~/.agents/skills/ui-test/`
(self-contained scripts, base URL from `$UI_BASE_URL`) for use in other
projects; in this repo the project skill above wins over the global one. In
any project, `/add-ui-test` (global command in
`~/.config/opencode/commands/`, backed by the global `add-ui-test` skill)
copies that skill into the project under `.agents/skills/ui-test/`, adapted to
the project's dev command, and verifies it with real screenshots.

Logging and tracing (built 2026-11-29; plan in
`docs/wip/logging-plan.md`). The owner chose logs stored inside Gloski, no
external service, and "actions and failures" at the default level.

- Everything logs through `log/slog`, set up in `internal/logger`. Reuse
  libraries rather than writing logging code: `veqryn/slog-context` adds
  context attributes, `lumberjack` rotates files.
- `X-Request-ID` is the trace ID. It is on the master's `api` line, on each
  command sent to an agent (`MasterMessage.trace_id`) and on the agent's lines
  for that command. `GET /api/logs?trace=<id>` shows one click end to end.
- Agents send their log lines to the master every 2 seconds; all lines are in
  `<data_dir>/logs.db` (7 days, 500,000 lines, not backed up).
- New code logs with `slog.InfoContext(ctx, "message", "key", value)` using
  the keys in `internal/logger`, and passes the request context to anything
  that talks to an agent. Reads and polling are debug; actions and failures
  are info or above.
- Bodies in logs are capped, JSON only and redacted; file contents and uploads
  are never logged. Set `GLOSKI_LOG_LEVEL=debug` to include read requests.
- The Logs page is `/logs` (`web/src/features/logviewer/`; the folder is not
  named `logs` because `web/.gitignore` ignores that name, which also hides it
  from Tailwind). It reads `GET /api/logs`, keeps its filters in the URL and
  uses TanStack Virtual for the list.
- Still to do: pushing the master's live log level to agents, and links from
  other pages (a failed job, a device) into `/logs`.

Live test recipe (the `live-test` skill has the full steps):

- `scripts/live.sh up` starts a scratch master with its own data directory on
  port 18080 (agent port 19090) and waits for its local device to be online.
  `scripts/live.sh agent <name>` adds an agent, `scripts/live.sh sshd` starts
  the test SSH server to deploy to, and `scripts/live.sh down` stops and
  removes everything.
- `scripts/ui.sh <path> [--phone] [step...]` opens one page of that scratch
  master in headless Chromium, clicks and types, and writes a screenshot, the
  page text and failed API calls (with trace IDs) to `web/.ui-check/`.
- By hand: run `bin/gloski -data <scratch dir> -port 18080` (the dashboard and
  agent builds are embedded). The agent port opens on every local address; set
  `GLOSKI_MASTER_AGENT_GRPC_URL` if Tailscale is absent and you want to deploy
  over SSH. `gloski setup` writes a config file if you prefer that to flags.
  Start extra agents with `GLOSKI_AGENT_MASTER_URL=http://127.0.0.1:<port>` and
  the join token from `<data_dir>/master-join-token`.

Pitfalls already hit:

- `pkill -f <pattern>` can match and kill the shell running it. Use `pkill -x`
  or `pgrep -x`.
- The Vite dev server is on port 3000, not 5173.
- A terminal test that waits for a marker must compute it (for example
  `FLOOD-$((1+1))-DONE`), because the typed command is echoed back.
- When replacing a SQLite database file, move `-wal` and `-shm` with it. A
  leftover WAL from an unclean stop replays the old database into the new file
  while `PRAGMA quick_check` still says `ok`.
- A pre-commit reviewer agent can fail on an API usage limit; `GLOSKI_SKIP_REVIEW=1`
  skips only that agent (mechanical checks still run) and must be disclosed.
- Opening a Radix AlertDialog from a context menu (Files Delete) can leave
  `body{pointer-events:none}` stuck after the dialog closes, making the whole
  page unclickable while looking normal. `DialogContent`/`AlertDialogContent`
  clear it in `onCloseAutoFocus`; do not remove that.

### The current development machine

These are facts about one machine, not requirements of the project.

- Go 1.27.4 is at `/usr/local/go`, linked into `/usr/local/bin`.
- protoc 3.21.12 with `protoc-gen-go` v1.36.6 and `protoc-gen-go-grpc` v1.5.1
  is under `/root/.local/share/gloski-tools`. These reproduce the checked-in
  generated code byte for byte:
  `PATH=/root/.local/share/gloski-tools/bin:/root/.local/share/gloski-tools/protoc/bin:$PATH make proto`
- `python3` is not installed; script with awk, perl or bun.
- `make` and `gcc` are not on PATH here; use the direct commands in the
  `Makefile`. `go test -race` cannot run without a C compiler.
- There is no SSH server and Tailscale is not running. Use the local test SSH
  server in `server/internal/provisioning/sshtest/sshd` to deploy agents
  locally (`scripts/live.sh sshd`).
