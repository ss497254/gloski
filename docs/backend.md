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
| SQLite database | Master-owned durable state, versioned by migrations |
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
| Master | Reconciler, scheduler & service health | Keeps managed services at their desired state (Start/Restart record it while offline, so reconnect acts on it), runs schedules, and runs each service's optional healthcheck script; offline devices are skipped with a reason |
| Master | Maintenance | Prunes finished jobs, trims check and metric history, creates nightly database and join-token backups |
| Master | Restore | Offline `gloski -restore` verifies a snapshot and swaps in the database and join token; a data-dir lock prevents restore while serving |
| Agent | Runtime | Runs jobs, handles small file ops and transfers, owns PTY sessions, runs probes and host tools, collects stats, forwards log lines |

## Connection lifecycle

1. The master starts its gRPC listeners: a Unix socket for its own agent and a
   TCP listener for remote agents that also answers plain HTTP.
2. The master starts its local agent as a supervised child process.
3. Remote agents are installed over SSH with binaries embedded in the master.
4. An agent opens the stream, registers its identity and build, and receives a
   device token, heartbeat interval, master grace period and any jobs to
   resume.
5. The master binds the stream to the device and starts accepting commands.
6. The agent sends heartbeats with its latest stats. The master keeps the
   newest values and bounded samples in memory for live views and history,
   triggers due probes when a view is active, and fans stats out to
   subscribers.
7. On a dropped stream the agent reconnects with backoff, reports the jobs it
   still holds, and replays missing output. An unhealthy local session is
   replaced by the master.

## Request flows

```
Browser ──HTTP/WS──▶ Master HTTP API ──gRPC command──▶ Agent runtime
```

- **Stats** — heartbeat → in-memory latest value and live fan-out, with bounded
  samples kept in memory for history charts. Live stats are pushed only while a
  view is subscribed; idle heartbeats continue.
- **Native probes** — configured on the master, requested on the heartbeat path,
  run by the agent with TCP/HTTP/DNS/TLS checks, aggregated in a bounded window
  and kept as check results. Scheduled runs pause when no dashboard view is
  active; an explicit run-now (Health page, or a failing matrix block) executes
  immediately on the chosen devices and stores the fresh result.
- **Jobs** — a browser request creates a master-owned job, the agent executes
  it, and output is gathered into sequenced chunks. The master appends
  output to one file per job, caps it, and pushes live deltas alongside tail-first HTTP
  reads. Stored jobs survive a dropped stream; a job the agent no longer holds
  after reconnect is marked abandoned.
- **Scripts and services** — saved tasks, schedules and services share the job
  pipeline. Services are children of the agent and end with it; the
  reconciler applies backoff and crash-loop protection and starts a service
  again when its job was abandoned because the agent exited. A service may
  carry a separate healthcheck script: the master runs it on the device
  (through the existing check channel, so no job is created per check) at its
  interval while the service runs, counts consecutive failures, and restarts
  the service through the reconciler once the threshold is reached — unless
  the restart policy is `never`. A result belonging to a job that was stopped
  or restarted mid-check is discarded, and manual start/restart clears the
  health counters. Start and Restart work while the device is offline by
  recording the desired state; the reconciler acts on reconnect.
- **Host tools** — the agent lists or controls the agent user's systemd
  units (`systemctl --user`; system units are not managed) and Podman
  containers using the device's own CLI, and reads a bounded tail of a unit's
  journal or a container's logs. Names are validated on the agent and
  no shell interpolation is involved.
- **Health views** — dashboard issues, check-matrix blocks, self-test and
  access lines, the first failing diagnosis step and device conditions all carry a reason
  code, a since-when where one is known, and at most one action the dashboard
  executes with existing calls. Conditions and the device events timeline are
  computed on read from cached facts (deployments, actions, jobs, checks,
  last-seen); reading them never probes the device, and no new table stores
  them.
- **Files** — small operations stay on the stream; downloads and uploads use a
  one-time transfer ID and one HTTP request on the agent port. Bytes never
  share the terminal or job lanes, and an upload replaces its target only when
  the whole body arrives.
  Copy and move on one device are agent requests with a conflict mode: a move
  is a rename, falling back to copy-then-delete across filesystems, and a copy
  is built under a part name and renamed into place. The master sends one
  request per item with a long timeout.
  A copy or move between devices is a background operation on the master,
  published on the fleet WebSocket. The master walks the source, creates
  folders and links on the target, sets folder modes and times after their
  contents, and sends each file one of two ways. Direct: the source serves a
  one-shot listener and the target pulls the file from the reported addresses.
  Master: a download from the source is joined in one pipe to an upload to the
  target, which writes the part file and keeps mode and time. A direct failure
  switches the rest of the operation to the master path. Source locations and
  the request names are in
  [implementation-notes.md](implementation-notes.md).
- **Terminal** — keystrokes and resize frames go to the agent; PTY output comes
  back into bounded per-session buffers. Sessions belong to the agent process
  and can be attached by multiple browsers, with recent output replayed on
  attach.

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

Durable state lives in the master's SQLite database (WAL mode, foreign keys on,
immediate transactions); fast-changing check and metric data lives beside it in
memory:

| Concern | Contents |
|---|---|
| Devices and deployments | Identity, status, SSH install records |
| Jobs and logs | Master-owned runs and their metadata; output kept in files |
| Scripts and targets | Saved tasks, schedules, services, per-device desired state |
| Checks and metrics | In-memory check results and a bounded window of metric samples |
| Actions and settings | Undoable device actions and live settings overrides |
| Migrations | Applied schema versions |

Agents hold no fleet database; a remote device holds only the small install
config the master wrote (master URL, join token, name), while running jobs,
terminal sessions and buffered output live only in memory. Every process an
agent starts ends with it: past the master grace period without the master, the
agent stops its jobs, services and terminals and exits.

## Configuration

Configuration comes from an optional JSON file, then environment overrides.
Some master settings are editable live from the dashboard and persisted.
See [Control Tower](tower.md) for the complete reference and
[implementation-notes.md](implementation-notes.md) for exact defaults.

## Build and test

`make build` produces one binary with the dashboard and agent builds for
several architectures inside it. Generated protobuf code is checked in, so a
protobuf compiler is only needed after editing the protocol definition. Test
commands and the build variants are in
[implementation-notes.md](implementation-notes.md).
