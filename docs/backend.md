# Backend Architecture

The Go backend produces two binaries: `gloski` (the master) and `gloski-agent`
(the device-side agent). They use one bidirectional gRPC stream for control and
a one-request HTTP endpoint on the agent port for bulk file transfers.

Terms are defined in [glossary.md](glossary.md), routes and payloads in
[http-api.md](http-api.md), tables and lifecycles in [data-model.md](data-model.md),
and source locations, symbols and tunables in
[implementation-notes.md](implementation-notes.md).

## Building blocks

| Building block | Role |
|---|---|
| HTTP/WebSocket server | Browser API, SPA serving, and the agent transfer endpoint |
| gRPC stream | One long-lived connection per device, carrying all commands and results |
| SSH installer | In-process deployment, start, stop and removal of remote agents |
| SQLite database | Master-owned durable state, versioned by migrations (baseline v1) |
| PTY | Terminal sessions on devices |
| Structured logging | Log lines from master and agents, correlated by trace ID |

## Responsibilities

| Side | Subsystem | Responsibility |
|---|---|---|
| Master | Browser API & SPA | HTTP/WebSocket endpoints, auth, origin checks, request logging, SPA fallback |
| Master | Agent stream & transfer | Tracks sessions, dispatches commands, correlates replies, bridges HTTP file transfers |
| Master | Fleet & deployments | Device registry, online status, SSH deployment records, live event fan-out |
| Master | Lifecycle | Local child-process supervision and remote reinstall loop with backoff |
| Master | Tailnet discovery | Reads tailnet peers directly from the local daemon |
| Master | Jobs, checks, metrics, actions | Persists jobs, scripts and the action/undo log; keeps check results and metric samples in memory |
| Master | Reconciler & scheduler | Keeps managed services at their desired state and runs schedules; offline devices are skipped with a reason |
| Master | Maintenance | Prunes finished jobs and old check/metric data, creates nightly database and join-token backups |
| Master | Restore | Offline `gloski -restore` verifies a snapshot and swaps in the database and join token; a data-dir lock prevents restore while serving |
| Agent | Runtime | Runs jobs, handles small file ops and transfers, owns PTY sessions, runs probes and host tools, collects stats, forwards log lines |

## Connection lifecycle

1. The master starts its gRPC listeners: a Unix socket for its own agent and a
   TCP listener for remote agents that also answers plain HTTP.
2. The master starts its local agent as a supervised child process.
3. Remote agents are installed over SSH with binaries embedded in the master.
4. An agent opens the stream, registers its identity and build, and receives a
   device token and its initial policies.
5. The master binds the stream to the device and starts accepting commands.
6. The agent sends heartbeats with its latest stats. The master keeps the
   newest values in memory for live views, persists bounded samples, triggers
   due probes when a view is active, and fans stats out to subscribers.
7. On a dropped stream the agent reconnects with backoff, reports the jobs and
   sessions it still holds, and replays missing output. An unhealthy local
   session is replaced by the master.

## Request flows

```
Browser ──HTTP/WS──▶ Master HTTP API ──gRPC command──▶ Agent runtime
```

- **Stats** — heartbeat → in-memory latest value and live fan-out, with bounded
  samples written for history charts. Live stats are pushed only while a view
  is subscribed; idle heartbeats continue.
- **Native probes** — configured on the master, requested on the heartbeat path,
  run by the agent with TCP/HTTP/DNS/TLS checks, aggregated in a bounded window
  and written as check results. Probes pause when no dashboard view is active.
- **Jobs** — a browser request creates a master-owned job, the agent executes
  it, and output is gathered into sequenced chunks. The master appends
  output to one file per job, caps it, and pushes live deltas alongside tail-first HTTP
  reads. Stored jobs survive a dropped stream; a job the agent no longer holds
  after reconnect is marked abandoned.
- **Scripts and services** — saved tasks, schedules and services share the job
  pipeline. Services are children of the agent and end with it; the
  reconciler applies backoff and crash-loop protection and starts a service
  again when its job was abandoned because the agent exited.
- **Host tools** — the agent lists or controls systemd units and Podman
  containers using the device's own CLI. Names are validated on the agent and
  no shell interpolation is involved.
- **Files** — small operations stay on the stream; downloads and uploads use a
  one-time transfer ID and one HTTP request on the agent port. Bytes never
  share the terminal or job lanes, and an upload replaces its target only when
  the whole body arrives.
  Copy and move on one device are `FILE_OP_COPY` / `FILE_OP_MOVE` requests with
  a `conflict` mode, handled by `internal/files/copy.go` on the agent: a move
  is a rename, falling back to copy-then-delete across filesystems (`EXDEV`),
  and a copy is built under `<target>.gloski-part` and renamed into place. The
  master sends one request per item with a 2-hour timeout
  (`master/device_files.go`, `POST .../files/copy`).
  A copy or move between devices is a background operation
  (`master/file_ops.go` keeps them in memory and publishes `file_op.updated`;
  `master/file_ops_run.go` does the work). The master walks the source with
  `FILE_OP_LIST` (entries carry `mode` and `link_target`), creates folders on
  the target with `FILE_OP_MKDIR` plus `meta` (a copy target, checked against
  the protected paths), recreates links with `FILE_OP_SYMLINK`, sets folder
  modes and times with `FILE_OP_SET_META` after their contents, and sends each
  file one of two ways. Direct: `ServeTransfer` to the source opens a one-shot
  listener (`internal/peertransfer`) and replies with port and addresses;
  `PullTransfer` to the target fetches it, sends `TransferProgress` and one
  `PullTransferResult` (`not_started` when no address answered). Master:
  a download `FileTransfer` from the source joined in one pipe to an upload
  `FileTransfer` with `meta` to the target, which writes the part file
  (`files.ReceiveCopy`) and keeps mode and time. `not_started` switches the
  rest of the operation to the master path.
- **Terminal** — keystrokes and resize frames go to the agent; PTY output comes
  back into bounded per-session buffers. Sessions belong to the device and can
  be attached by multiple browsers, with recent output replayed on attach.

## Logging and tracing

The master and agents write structured log lines. The master stores its own
lines and batches from every agent in a dedicated log store and serves them
through the log API; an agent that cannot reach the master keeps its lines and
sends them on reconnect.

A browser request's trace ID follows into every agent command it causes and
onto the lines those commands write. Each HTTP request also produces a `span`
line with a span ID and parent span ID, so operations can be laid out as a
waterfall under one trace. Caller fields (`ip`, `client_ip`, `user`, `auth`,
`client`, `ua`, `route`, redacted `query`, byte counts) say who called us.
`observability_level` (`full` by default, then `normal` or `lean`) controls
capture breadth: at `full` every request and read-span is kept, allowlisted
non-secret headers are recorded, and body caps are larger; `full` also implies
`debug`. `lean` drops caller fields, header capture,
body capture and spans. `log_level` sets severity when `observability_level` is not `full`. Bodies in logs
are capped and redacted; file contents and uploads are never logged.

## State

All durable state lives in the master's SQLite database (WAL mode, foreign keys
on, immediate transactions):

| Concern | Contents |
|---|---|
| Devices and deployments | Identity, status, cached stats, SSH install records |
| Jobs and logs | Master-owned runs, byte-indexed streamed output |
| Scripts and targets | Saved tasks, schedules, services, per-device desired state |
| Checks and metrics | In-memory check results and 1-hour metric samples |
| Actions and settings | Undoable device actions and live settings overrides |
| Migrations | Applied schema versions |

Agents hold no durable fleet state; credentials, running jobs, terminal sessions
and buffered output live only in memory. Every process an agent starts ends
with it: past the master grace period without the master, the agent stops its
jobs, services and terminals and exits.

## Configuration

Configuration comes from an optional JSON file, then environment overrides.
Some master settings are editable live from the dashboard and persisted.
See [Control Tower](tower.md) for the complete reference and
[implementation-notes.md](implementation-notes.md) for exact defaults.

## Build and test

```bash
cd server
go test ./...
go vet ./...
```

Build with `make build` from the repository root to produce one binary with
the dashboard and agent builds for several architectures inside it.
`make build-server` skips the frontend and embeds whatever
`server/internal/webui/dist/` holds from the last `make build-web`. Generated
protobuf code is checked in, so a protobuf compiler is only needed after
editing the protocol definition.
