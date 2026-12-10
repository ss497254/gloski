# Architecture Overview

Gloski is a master/agent control tower for Linux devices on a private network,
usually a Tailnet. One `gloski` master serves the dashboard and owns all state.
Every device — including the master itself — runs a stateless `gloski-agent`.

Terms are defined in [glossary.md](glossary.md). The HTTP contract is in
[http-api.md](http-api.md), the database in [data-model.md](data-model.md), and
code-level details in [implementation-notes.md](implementation-notes.md).

## Components

| Component | Responsibility |
|---|---|
| `gloski` (master) | Serves the SPA and browser API, owns device/job/log/check/metric state, supervises the local agent, deploys and manages remote agents |
| `gloski-agent` | Executes jobs, serves files and terminals, inspects services and containers, runs native probes, collects and streams device usage, forwards its own logs |
| Browser | Talks only to the master over HTTP/WebSocket |

```
Browser ──HTTP/WS──▶ Master ──gRPC──▶ agent on A (master host)
                       │
                       ├───────gRPC──▶ agent on B
                       └───────gRPC──▶ agent on C
```

## Communication design

The master and agents use one bidirectional gRPC stream per device. The local
agent connects over a Unix socket; remote agents over h2c on the agent port,
reachable on every local address (LAN, bridge and Tailscale).

- **One stream for control.** Registration, heartbeats, job output, small file
  operations, terminal I/O, probe requests, host-tool requests, master-grace
  and stats-cadence updates, and agent logs all travel on it. Sends are
  serialized, and each command carries a request ID so replies and chunks can
  be matched to it.
- **A second lane for bulk bytes.** File contents never travel on the stream.
  The master announces a one-time transfer ID on the stream and the agent makes
  one plain HTTP request to the agent port to fetch an upload or post a
  download. A stalled or large transfer therefore cannot delay a terminal or a
  job.
- **Copies between devices.** A copy or move from one device to another is a
  background operation on the master. For each file the master asks the source
  agent to serve it on a short-lived listener (an ephemeral port on all its
  addresses, a one-time id, closed after the file, after a short idle period
  or on cancel) and tells the target agent to pull it from the reported
  addresses, Tailscale first. When the target reaches none of them, that file
  and the rest of the operation go through the master instead: it joins a
  download from the source to an upload to the target in one unbuffered pipe.
  Either way the bytes never touch the browser, and the target writes a part
  file it renames when complete.
- **Trace propagation.** A browser request's trace ID is stamped on the agent
  commands it causes and on the resulting log lines, so one click can be
  reconstructed end to end from the log view.
- **Compatibility gate.** The master and agent check compatibility at
  registration. An incompatible agent is refused, exits, and is replaced by the
  master with its own build.

The browser never speaks gRPC; the master translates each HTTP/WS call into the
matching agent command and sends it over that device's authenticated stream.

## State ownership

All durable state lives in the master's SQLite database: devices and
deployments, jobs, scripts and managed services,
device actions and settings. Check results, metric samples and live stats
are kept in memory only. Job output is kept
in one file per job under `<data_dir>/job-logs/`, and Gloski's own logs in a
separate log store.

Agents keep no durable fleet state. A remote device holds only the small
install config the master wrote (master URL, join token, name); running jobs,
terminal sessions and buffered output live only in memory. Everything an agent
starts (jobs, services, terminals) is its own child and ends with it. An agent
that cannot reach the master for longer than the grace period (a master
setting, 5 minutes by default) stops everything it started and exits; the
master reinstalls it over SSH and restarts its services. After a restart an
agent re-registers with the master. Jobs and terminal sessions are owned by the
agent process rather than by the connection: jobs keep running and replay
output after a stream drop, while a terminal session survives a drop and ends
when it is closed explicitly, when its shell exits, or when the agent exits.

## Device lifecycle

- **Master device:** the master runs its own agent as a supervised child
  process and replaces it if the session stays unhealthy.
- **Remote devices:** the master owns the agent's lifecycle. It installs agents
  over SSH, then watches every deployment and reruns the same repeatable
  install script when an agent is disconnected beyond a grace period or runs a
  different build. Agents never restart, update or install themselves, and
  stopped deployments are left alone.

The single repair action covers a crash, reboot, wiped install directory, old
build and refused incompatible agent. Failures back off and reasons are shown
on the device in plain language. See [Control Tower](tower.md).

## Data flows

**Stats** — the agent reads host statistics once per heartbeat and sends them
on the stream. The master keeps the latest values in memory for live views,
keeps a bounded window of metric samples in memory, and
broadcasts live values to subscribers.

**Jobs** — a browser request is stored as a master-owned job, sent as a command,
and executed by the agent. Output is gathered into small sequenced chunks and
streamed back; the master appends it to one file per job, caps it, and pushes live
log deltas. Logs can also be read tail-first over HTTP.

**Scripts and services** — saved tasks, schedules and long-running services use
the same job pipeline. Services are ordinary children of the agent and are
reconciled by the master with restart backoff and crash-loop protection; a
service whose agent exited is started again when the agent returns, and
Start/Restart recorded while a device is offline take effect on reconnect. A
service may also carry a healthcheck script the master runs on the device at
an interval; repeated failures restart it unless its policy is `never`. Host tools (the agent user's systemd units and containers) are a separate
read/control path through the device's own CLI with names validated before use,
including a bounded tail of a unit's or container's logs.

**Files and terminal** — browser HTTP/WS requests become gRPC commands on the
stream; only file contents use the HTTP transfer lane. Copies between devices
run as in-memory file operations on the master, with progress pushed on the
fleet WebSocket. Terminal sessions are owned by the agent process and shared
between browsers, with recent output replayed on attach.

**Logs** — the master stores its own structured lines together with batches
from every agent. A trace ID links a browser action to all lines it caused.

**Checks** — optional native probes are requested on the heartbeat path and
their bounded results feed the fleet check matrix; a probe can also be run on
demand from the Health page. Unknown and stale results are never shown as
failures. Every failing health surface (dashboard issues, matrix blocks,
self-test lines, the first failing diagnosis step, device conditions) carries a reason, a
since-when where known, and one working fix button executed through the
existing API calls. The device overview's conditions and events timeline are
computed from cached facts at read time — they never probe the device.

## Dashboard routes

| Path | Purpose |
|---|---|
| `/` | Dashboard: devices launchpad, conditional attention alerts, recent tasks |
| `/devices` | Device list and agent deployment |
| `/scripts` | Fleet scripts, scheduled tasks, and managed services |
| `/health` | Fleet health verdict, check matrix, configured probes with run-now, master self-test, SSH access check |
| `/logs` | Master and agent log lines with filters and trace following |
| `/devices/:deviceId` | Device overview: conditions, live stats and tabbed metric history charts, top processes, disks, host and network interfaces, events timeline |
| `/devices/:deviceId/files` · `/terminal` · `/jobs` · `/services` · `/containers` · `/settings` | Device tools |
| `/settings` | Appearance, master behaviour, maintenance/backups, runtime info |

## Configuration

`gloski` runs in master mode; `gloski-agent` always runs in agent mode. Tailnet
peers come from the tailscaled LocalAPI rather than by shelling out to a CLI;
remote provisioning runs over SSH from the master. Some master settings can be changed live from the dashboard and
persist across restarts. See [Control Tower](tower.md) for the full reference.

## Security model

- Keep the dashboard on a trusted network, usually the Tailnet; use
  `tailscale serve` for HTTPS.
- The agent gRPC port is h2c and binds every local address; keep it on trusted
  networks and never expose it to the internet.
- SSH host keys are trusted once and remembered by the master.
- An optional API key or JWT protects the browser-facing master API.
- Writes and WebSocket handshakes are same-origin only.
