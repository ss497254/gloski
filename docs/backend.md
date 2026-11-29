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
| Master | Jobs, checks, metrics, actions | Persists job logs, probe/check results, metric samples, scripts and the action/undo log |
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
  it, and output is gathered into sequenced chunks. The master stores
  byte-indexed logs, caps them, and pushes live deltas alongside tail-first HTTP
  reads. Stored jobs survive a dropped stream; a job the agent no longer holds
  after reconnect is marked abandoned.
- **Scripts and services** — saved tasks, schedules and services share the job
  pipeline. Services run detached from the agent so they survive agent
  restarts, carry a per-device disconnect policy, and are reconciled with
  backoff and crash-loop protection.
- **Host tools** — the agent lists or controls systemd units and Podman
  containers using the device's own CLI. Names are validated on the agent and
  no shell interpolation is involved.
- **Files** — small operations stay on the stream; downloads and uploads use a
  one-time transfer ID and one HTTP request on the agent port. Bytes never
  share the terminal or job lanes, and an upload replaces its target only when
  the whole body arrives.
- **Terminal** — keystrokes and resize frames go to the agent; PTY output comes
  back into bounded per-session buffers. Sessions belong to the device and can
  be attached by multiple browsers, with recent output replayed on attach.

## Logging and tracing

The master and agents write structured log lines. The master stores its own
lines and batches from every agent in a dedicated log store and serves them
through the log API; an agent that cannot reach the master keeps its lines and
sends them on reconnect.

A browser request's trace ID follows into every agent command it causes and
onto the lines those commands write. Asking the log API for that trace ID
returns one click's whole story across the master and the device. Read and
polling lines are quieter than actions and failures. Bodies in logs are capped
and redacted; file contents and uploads are never logged.

## State

All durable state lives in the master's SQLite database (WAL mode, foreign keys
on, immediate transactions):

| Concern | Contents |
|---|---|
| Devices and deployments | Identity, status, cached stats, SSH install records |
| Jobs and logs | Master-owned runs, byte-indexed streamed output |
| Scripts and targets | Saved tasks, schedules, services, per-device desired state |
| Checks and metrics | Check results and bounded metric samples |
| Actions and settings | Undoable device actions and live settings overrides |
| Migrations | Applied schema versions |

Agents hold no durable fleet state; credentials, running jobs, terminal sessions
and buffered output live only in memory. Detached services keep a small metadata
file and their own output log on the device so they can be adopted after an
agent restart.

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

Build with `make build-server` from the repository root, which cross-builds and
embeds agents for several architectures. Generated protobuf code is checked in,
so a protobuf compiler is only needed after editing the protocol definition.
