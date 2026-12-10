# Implementation notes

This is the code-level companion to the design docs. The main docs describe
behaviour, flows and design; this page records the concrete source locations,
symbols and tunables that change with the code, so they stay out of the design
docs. If a value here goes stale when you change code, update it here in the
same commit.

## Toolchain

- Go 1.26+; module `github.com/ss497254/gloski`, server code in `server/`.
- React 19 + TypeScript, Vite dev server on port 3000, Bun for the frontend in
  `web/`.
- gRPC definitions in `server/proto/agentv1/agent.proto`; generated Go code is
  checked in. Regenerate with `make proto`.
- Master cross-builds agents for `amd64`, `arm64` and `arm` and embeds them.
- Server libraries: `net/http`, `gorilla/websocket`, gRPC/protobuf,
  `golang.org/x/crypto/ssh`, `modernc.org/sqlite`, `creack/pty`, `log/slog`
  with `veqryn/slog-context` and `natefinch/lumberjack`.
- Frontend libraries: React 19, TypeScript, Vite, Tailwind CSS v4,
  shadcn/ui + Radix, Zustand, xterm.js, Chart.js, TanStack Virtual.

## Source map

| Area | Source |
|---|---|
| Master HTTP API, dashboard, self-test, lifecycle, reconciler, scheduler | `server/internal/master/` |
| Master side of the agent stream | `server/internal/master/agentstream/` |
| Agent runtime (jobs, files, transfers, terminal, probes, host tools) | `server/internal/agent/` |
| Protocol definitions and generated code | `server/proto/agentv1/` |
| SQLite migrations (baseline v1) | `server/internal/database/migrations.go` |
| Devices, deployments, fleet events | `server/internal/fleet/` |
| SSH deployment and scripts | `server/internal/provisioning/`, `server/internal/agentdist/` |
| Jobs, checks, metrics, actions, scripts | `server/internal/jobs/`, `checks/`, `metrics/`, `actions/`, `scripts/` |
| Filesystem policy and operations | `server/internal/files/` |
| Stats collection | `server/internal/system/` |
| Config defaults and env overrides | `server/internal/config/` |
| Error codes | `server/internal/errcode/` |
| Health actions, device conditions/events, fleet probes, service healthchecks | `server/internal/master/health_action.go` (closed action kinds), `device_conditions.go` (conditions + events), `probes.go` (scheduled + run-now), `healthcheck.go` (service health runner), `health.go`, `selftest.go`, `selftest_checks.go`, `health_access.go`, `dashboard.go` (issues), `check_matrix.go` (blocks) |
| HTTP compression and embedded builds | `server/internal/httpapi/gzip.go`, `server/internal/master/spa.go`, `server/internal/agentdist/` (gzipped embedded agent builds) |
| Master wiring and process defaults | `server/internal/master/wiring.go`, `server/cmd/gloski/main.go` |
| Logging setup, log storage, log endpoint | `server/internal/logger/`, `logstore/`, `server/internal/master/logs.go` |
| Router, navigation and pages | `web/src/App.tsx`, `web/src/app/`, `web/src/features/` |
| Browser clients | `web/src/shared/api/`, `web/src/shared/tower/` |

## Compatibility and protocol

- The install script verifies binary size and SHA-256 before staging a swap;
  see `agentdist/install-agent.sh`.
- The master and agent check a protocol version at registration. A mismatch is
  refused, the agent exits, and the master's lifecycle installs its own build.
  The constant lives in `server/proto/agentv1/version.go`; it is deliberately
  not quoted in the design docs.
- Every command on the stream carries a request ID and a trace ID
  (`MasterMessage.request_id` / `trace_id`). `MasterMessage.Describe` classifies
  a command as routine or an action, which decides its log level.
- New file content operations must not be added to the stream as byte chunks;
  use the one-request HTTP transfer path on the agent port.

## File operation mechanics

- Small operations (list, stat, read, write, mkdir, rename, delete) are agent
  stream requests. A same-device copy or move (`FILE_OP_COPY` / `FILE_OP_MOVE`)
  with a `conflict` mode is handled by `internal/files/copy.go` on the agent:
  a move is a rename, falling back to copy-then-delete across filesystems
  (`EXDEV`), and a copy is built under `<target>.gloski-part` and renamed into
  place. The master sends one request per item; copy, move and recursive
  delete get a 2-hour timeout (`agentstream/server.go`) through
  `POST .../files/copy`.
- A browser copy or move between devices is `POST .../files/copy` with
  `source_device`. `master/file_ops.go` keeps operations in memory and
  publishes `file_op.updated`; `master/file_ops_scan.go` plans each item and
  `master/file_ops_copy.go` copies it; `master/file_ops_transfer.go` sends
  the bytes.
- The walk uses `FILE_OP_LIST` (entries carry `mode` and `link_target`),
  `FILE_OP_MKDIR` with `meta` (a copy target, checked against the protected
  paths), `FILE_OP_SYMLINK`, and `FILE_OP_SET_META` after folder contents.
- Direct transfer: `ServeTransfer` to the source asks its agent to open a
  one-shot listener in `internal/peertransfer` and reply with port and
  addresses; `PullTransfer` to the target fetches it, sends
  `TransferProgress` and one `PullTransferResult` (`not_started` when no
  address answered). Master transfer: a `FileTransfer` download from the source
  joined in one pipe to a `FileTransfer` upload with `meta` to the target, which
  writes the part file (`files.ReceiveCopy`) and keeps mode and time. A direct
  `not_started` switches the rest of the operation to the master path.

## Master-side tunables

| Behaviour | Where | Value |
|---|---|---|
| Local agent session check / unhealthy threshold | `master/agent_transport.go` | 5 s / 20 s |
| Remote lifecycle scan / disconnect grace / backoff | `master/lifecycle.go` | 15 s / 45 s / 1–15 min |
| Tailnet bind retry | `master/agent_transport.go` | 15 s |
| Service reconciliation / scheduler tick | `master/reconciler.go`, `master/scheduler.go` | 5 s / 10 s |
| gRPC keepalive | `master/server.go`, `agent/agent_dial.go` | 20 s / 10 s timeout |
| Browser HTTP server header read / idle | `master/run.go` | 10 s / 120 s |
| Fleet WebSocket ping / pong deadline | `fleet/hub.go` | 25 s / 60 s |
| Job log cap / retention | `jobs/logs.go`, `jobs/queries.go` | 10 MB / 30 days |
| Check history kept per pair | `checks/store.go` | 20 |
| Metric sample interval / retention | `metrics/store.go` | 10 s / 1 hour |
| Log store retention / cap | `logstore/` | 7 days / 500,000 lines |
| Agent log batching to master | `agentstream` | every 2 s |
| Terminal backlog on the master | `agentstream/terminal.go` | 4 MB |
| Terminal replay from the agent | `agent/agent_terminal.go` | 128 KB, sent only to the attaching viewer |
| Terminal WebSocket read limit | `master/device_terminal.go` | 1 MB |
| Host tool CLI error text | `agent/agent_hosttools.go` | one line, capped |
| File / host-tool request deadlines | `agentstream/server.go` | 20 s / 25 s |
| Process / check request deadlines | `agentstream/server.go` | 10 s each |
| Fleet broadcast minimum interval | `master/fleet_loop.go` | 5 s |
| gRPC keepalive enforced minimum | `master/server.go` | 10 s |
| Maintenance first run / repeat | `master/maintenance.go` | shortly after start / daily |
| History query default / maximum rows | `metrics/store.go` | 10,000 / 20,000 |
| Native probe idle suppression | `master/probes.go` | 3 min without a dashboard view |
| Finished file operations kept | `master/file_ops.go` | newest 50, 1 hour |
| Peer transfer dial / listener idle | `peertransfer/peertransfer.go` | 2 s per address / 60 s |
| Service crash-loop threshold | `master/reconciler.go` | 5 failures under 60 s |
| SSH access check | `master/health_access.go` | 4 at a time, 25 s each, 5 s cache |
| Service healthcheck | `scripts/types.go`, `master/healthcheck.go` | shell probe, 9 s timeout (below the 10 s check deadline); defaults 60 s interval / 3 failures, 10 s minimum interval |
| Host-tool logs | `agent/agent_hosttools.go` | last 500 lines, capped at 64 KB |
| Process list cache | `system/service.go` | 750 ms |
| Fleet stats cadence | `master/wiring.go`, `master/agentstream/policy.go` | 2 s per-device subscribers, 5 s fleet-wide (seconds pushed to agents) |
| HTTP gzip | `httpapi/gzip.go`, `master/spa.go`, `Makefile` | bodies ≥ 1 KB; embedded assets over 64 KB and agent builds stored gzipped (decompressed or served stored by `spa.go`/`agentdist`) |
| Master GC target | `cmd/gloski/main.go` | `GOGC` 50 when `GOGC` is unset |

## Agent-side tunables

| Behaviour | Where | Value |
|---|---|---|
| Job output chunking | `agent/agent_jobs.go` | up to 32 KB or 100 ms |
| Buffered output across a dropped stream | `agent/agent_jobs.go` | 4 MB |
| Job stop grace (SIGTERM to SIGKILL) | `agent/agent_jobs.go` | 5 s |
| Stop command on cancel / on agent exit | `agent/agent_lifetime.go` | 10 s / 3 s |
| Master grace period (agent exits without the master) | `master/tower_settings_validate.go`, `agent/agent_lifetime.go` | 5 min default, 1 min to 24 h |
| Installed agent log rotation | `agentdist/install-agent.sh` | 1 MB |
| Process list | `system/service.go` | one `/proc/<pid>/stat` read per process; owner and command filled only for rows returned (cached 750 ms) |

## Logging

- Both binaries use `log/slog` with `veqryn/slog-context` and rotate text logs
  with `natefinch/lumberjack`.
- The master's JSON sink writes into `<data_dir>/logs.db` (`internal/logstore`);
  agent lines arrive in batched `LogBatch` messages and are stored alongside
  master lines. Lines written while an agent is offline are sent on reconnect.
- Shared attribute keys live in `internal/logger`: `trace`, `device`, `request`,
  `job`. New code logs with `slog.*Context(ctx, ...)` and passes the request
  context into anything that reaches an agent.
- The trace ID is the request's `X-Request-ID`; `GET /api/logs?trace=<id>`
  returns the whole sequence across master and agent.
- Request bodies in logs are capped at a few KiB and redacted for tokens,
  passwords, keys, secrets, authorization and credential fields. Health checks
  and static assets are skipped; non-API paths are debug-only.
- The log store batches writes into a bounded queue and warns with a synthetic
  line if that queue overflows; agent buffers are bounded and drop the oldest
  lines while offline.

## Browser client

- One `HttpClient` (`web/src/shared/api/http.ts`) handles transport, timeouts,
  request IDs, console tracing and `GloskiError`.
- Device resources (`files`, `jobs`, `system`, `terminal`) return
  `{ data, error }`; master helpers in `web/src/shared/tower/client.ts` return
  data and throw.
- Default timeout is 30 s; slow master actions allow 10 minutes; uploads have
  no timeout.
- Device clients are scoped to `/api/devices/{id}/api`.
- Master helpers cover info, dashboard, fleet socket, peers, deploy/lifecycle,
  diagnose, actions/undo, device conditions/events, history, top processes,
  probes (list/run-now) and SSH access, self-test, scripts/targets, host tools
  and their logs, and the log viewer (`listLogs` with the `after` delta cursor
  for live refresh). Health actions execute through these helpers from the
  shared `HealthActionButton` (`web/src/shared/components/`).

## Frontend internals

- The master keeps its own list of browser routes for SPA fallback responses;
  it must be kept in sync with the router. The `services` and `containers`
  device tabs are included, so reloading either returns the SPA with HTTP 200.
- The device overview window ends at the newest sample (live sample if present,
  otherwise the last recorded history sample), not at wall-clock now. A cached
  snapshot therefore shows its own last minutes rather than an empty chart.
- Charts use Chart.js with a linear time axis anchored at the newest sample;
  `web/src/features/devices/lib/history.ts` and `web/src/shared/lib/chart.ts`
  prepare points and bounds; ranges are 5m/30m/1h.
- The overview component is `Overview.tsx`, with `ConditionsCard.tsx`,
  `ProcessesCard.tsx` (Kill re-verifies pid+name+user, then runs `kill <pid>`
  as a job) and `EventsCard.tsx` beside it. Usage charts are tabbed
  (CPU/Memory/Disk/Load/Network, one at a time); warn thresholds appear in
  the CPU and memory subtitles. The Health page's probes section is
  `ProbesCard.tsx` in `features/dashboard/components/`.
- The device Jobs form is split across `JobForm.tsx`, `JobFormOptions.tsx`,
  `JobFormActions.tsx`, `useJobRunner.ts`, `lib/saved-script.ts` and
  `lib/script-run.ts`.
- The Files editor uses Monaco on desktop and CodeMirror on mobile; pinned
  folders are kept in browser `localStorage`, per device.
- Files state is split by concern: the clipboard in `stores/files.ts` with
  helpers in `lib/clipboard.ts`, one paste path in `hooks/usePaste.ts`,
  cross-device operations in `stores/fileOps.ts` and `lib/file-ops.ts` (synced
  by `hooks/useFileOpSync.ts`, shown in `components/TransfersPanel.tsx`), and
  the split view as a second full pane: `components/FilesPane.tsx` (static
  pieces in `FilesPaneParts.tsx`) inside `FilesPaneProvider`
  (`context/FilesContext.tsx`) with drag-and-drop in `hooks/drag-and-drop.ts`.
  Selection, sort, view mode and filter are per pane
  (sort/view in localStorage per pane); the last folder per pane and device
  is kept in memory in `lib/last-folder.ts` so tab and device switches
  restore it. Miller columns (`components/FilesColumns.tsx`, ancestors from
  `columnPaths` in `lib/paths.ts`) are a third view mode per pane;
  column listings reload on the shared `refreshTick` (stores/files.ts),
  which the pane refresh bumps. Batch 2 adds the agent listing's owner/group
  lookup (`server/internal/files/list.go`), the per-pane `showHidden` pref,
  in-memory scroll positions (`lib/scroll-memory.ts`), the `?`
  `ShortcutsDialog` (`components/ShortcutsDialog.tsx`), and
  hide-earliest-columns sizing via the `ResizeObserver` in `FilesColumns`.
- The log list uses TanStack Virtual; URL query parameters hold its filters.
- Mobile rules: `h-dvh` instead of `h-screen`, 16px form controls below the
  primary breakpoint, horizontally scrolling tab row, coarse-pointer media
  query for terminal keys (Ctrl sticky, Esc, Tab, arrows, `|`, `/`, `-`, `~`,
  `^C`, `^D`), and an `interactive-widget` viewport hint so the layout shrinks
  when the on-screen keyboard opens.
- Sticky headers use a lower layer; drawers, dialogs, menus, tooltips and the
  full-screen preview share the top layer.
- A plain `go build ./cmd/gloski` works, but a master built that way can only
  install agents if a matching `gloski-agent` binary sits next to it.
  `make build-server` embeds the cross-built agents and skips the frontend,
  embedding whatever `server/internal/webui/dist/` holds from the last
  `make build-web`.

## Verification

```bash
cd server && go test ./... && go vet ./...
cd web && bun run type-check && bun run test && bun run build
cd web && bun test src/shared/api src/shared/tower   # browser client only
make ui-check   # every page at desktop and phone size, headless Chromium
```

`make ui-check` fails on page errors, calls to routes the master does not have,
right-edge overflow or a wrapped device tab bar. Screenshots land in
`web/.ui-check/`. It needs a Chromium Playwright can drive: set `CHROME_PATH`
or run `bunx playwright-core install chromium` once.
