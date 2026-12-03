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
| Logging setup, log storage, log endpoint | `server/internal/logger/`, `logstore/`, `server/internal/master/logs.go` |
| Router, navigation and pages | `web/src/App.tsx`, `web/src/app/`, `web/src/features/` |
| Browser clients | `web/src/shared/api/`, `web/src/shared/tower/` |

## Compatibility and protocol

- The install script verifies binary size and SHA-256 before staging a swap;
  see `agentdist/install-agent.sh`.
- The master and agent check a protocol version at registration. A mismatch is
  refused, the agent exits, and the master's lifecycle installs its own build.
  The constant lives in `server/proto/agentv1/version.go`; it is deliberately
  not quoted in the design docs. It is currently 1.
- Every command on the stream carries a request ID and a trace ID
  (`MasterMessage.request_id` / `trace_id`). `MasterMessage.Describe` classifies
  a command as routine or an action, which decides its log level.
- New file content operations must not be added to the stream as byte chunks;
  use the one-request HTTP transfer path on the agent port.

## Master-side tunables

| Behaviour | Where | Value |
|---|---|---|
| Local agent session check / unhealthy threshold | `master/agent_transport.go` | 5 s / 20 s |
| Remote lifecycle scan / disconnect grace / backoff | `master/lifecycle.go` | 15 s / 45 s / 1–15 min |
| Tailnet bind retry | `master/agent_transport.go` | 15 s |
| Service reconciliation / scheduler tick | `master/reconciler.go`, `master/scheduler.go` | 5 s / 10 s |
| gRPC keepalive | `master/run.go`, `master/server.go` | 20 s / 10 s timeout |
| Fleet WebSocket ping / pong deadline | `fleet/hub.go` | 25 s / 60 s |
| Job log cap / retention | `jobs/store.go` | 10 MB / 30 days |
| Check history kept per pair | `checks/store.go` | 20 |
| Metric sample interval / retention | `metrics/store.go` | 10 s / 1 hour |
| Log store retention / cap | `logstore/` | 7 days / 500,000 lines |
| Agent log batching to master | `agentstream` | every 2 s |
| Terminal backlog on the master | `agentstream/terminal.go` | 4 MB |
| Terminal replay from the agent | `agent/agent_terminal.go` | 128 KB, sent only to the attaching viewer |
| Terminal WebSocket read limit | `master/device_terminal.go` | 1 MB |
| Host tool CLI error text | `agent/agent_hosttools.go` | one line, capped |
| File / host-tool / WebSocket deadlines | `agentstream/server.go` | 20 s / 25 s / 120 s idle |
| Process / check request deadlines | `agentstream/server.go` | 10 s each |
| Fleet broadcast minimum interval | `master/fleet_loop.go` | 5 s |
| gRPC keepalive enforced minimum | `master/server.go` | 10 s |
| Maintenance first run / repeat | `master/maintenance.go` | shortly after start / daily |
| History query default / maximum rows | `metrics/store.go` | 10,000 / 20,000 |

## Agent-side tunables

| Behaviour | Where | Value |
|---|---|---|
| Job output chunking | `agent/agent_jobs.go` | up to 32 KB or 100 ms |
| Buffered output across a dropped stream | `agent/agent_jobs.go` | 4 MB |
| Job stop grace (SIGTERM to SIGKILL) | `agent/agent_jobs.go` | 5 s |
| Stop command on cancel / on agent exit | `agent/agent_lifetime.go` | 10 s / 3 s |
| Master grace period (agent exits without the master) | `master/tower_settings.go`, `agent/agent_lifetime.go` | 5 min default, 1 min to 24 h |
| Installed agent log rotation | `agentdist/install-agent.sh` | 1 MB |
| Process list | `agent/agent_files.go` | one `/proc` read per returned row; owner and command filled only for rows shown |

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
  diagnose, actions/undo, history, self-test, scripts/targets, host tools and
  the log viewer.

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
- The overview component is `Overview.tsx`; there is no separate top-processes
  widget. The process count is part of the load chart subtitle.
- The device Jobs form is split across `JobForm.tsx`, `JobFormOptions.tsx`,
  `JobFormActions.tsx`, `useJobRunner.ts`, `lib/saved-script.ts` and
  `lib/script-run.ts`.
- The Files editor uses Monaco on desktop and CodeMirror on mobile; pinned
  folders are kept in browser `localStorage`, per device.
- The log list uses TanStack Virtual; URL query parameters hold its filters.
- Mobile rules: `h-dvh` instead of `h-screen`, 16px form controls below the
  primary breakpoint, horizontally scrolling tab row, coarse-pointer media
  query for terminal keys (Ctrl sticky, Esc, Tab, arrows, `|`, `/`, `-`, `~`,
  `^C`, `^D`), and an `interactive-widget` viewport hint so the layout shrinks
  when the on-screen keyboard opens.
- Sticky headers use a lower layer; drawers, dialogs, menus, tooltips and the
  full-screen preview share the top layer.
- A plain `go build ./cmd/gloski` works, but a master built that way can only
  install agents if a matching `gloski-agent` binary sits next to it; `make
  build-server` embeds the cross-built agents.

## Verification

```bash
cd server && go test ./... && go vet ./...
cd web && bun run type-check && bun run test && bun run build
make ui-check   # every page at desktop and phone size, headless Chromium
```

`make ui-check` fails on page errors, calls to routes the master does not have,
right-edge overflow or a wrapped device tab bar. Screenshots land in
`web/.ui-check/`. It needs a Chromium Playwright can drive: set `CHROME_PATH`
or run `bunx playwright-core install chromium` once.
