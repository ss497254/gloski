# Control Tower

Gloski is master/agent only. One `gloski` master serves the dashboard and keeps
all state; `gloski-agent` runs on every device, including the master host.

```
Browser ──HTTP/WS──▶ Master (dashboard + state + proxy)
                         │ gRPC (one bidi stream per device)
        ┌────────────────┼────────────────┐
        ▼                ▼                ▼
   agent on A        agent on B        agent on C
   (master host,     (run by master)   (run by master)
    child process)
```

A, B, and C all appear in Fleet. The master device is badged **Master**. Every
dashboard action goes to the master, which forwards it to the right agent.

## Communication

- **Master ↔ agent:** gRPC only, one bidirectional stream.
  - Local agent: gRPC over `<data_dir>/agent.sock`.
  - Remote agents: gRPC h2c on the agent port, bound to every local unicast
    address (LAN, bridge and Tailscale alike). The master keeps looking for
    interfaces that appear later and binds them too.
  - The agent sends registration, heartbeats/stats, job startup/output/result,
    file/process results, native check results, host-tool results, terminal
    lists and its own log lines; the master sends jobs, file requests, terminal
    I/O, probe requests, host-tool requests, the master grace period (in the
    registration reply and live when it changes), stats stream cadence
    controls and shutdown. Incompatible protocol versions are
    refused and replaced by the lifecycle. Bulk file contents use a separate
    HTTP request on the same agent port.
- **Agent ↔ agent (copies between devices only):** the source agent opens a
  short-lived TCP listener on an ephemeral port on all its addresses for one
  file, protected by a one-time id, and reports its port and non-loopback
  addresses (Tailscale first, then LAN, then the rest, bridges last). The
  target agent dials each address in turn with a short timeout and fetches the
  file over plain HTTP. The listener closes after the file is sent, after a
  short idle period without a request or progress, or when the master cancels. If the target reaches no
  address the master copies the file itself (download from the source joined
  to an upload to the target), and does so for the rest of that operation.
  Settings → "Direct device-to-device transfers" turns the direct path off.
- **Browser → master:** plain HTTP/WS. The master translates those calls into
  gRPC commands; the browser never talks to an agent. The only plain HTTP on
  the master's agent port is the health check and the transfer endpoints agents
  use to move file contents (see [http-api.md](http-api.md)).

## Ephemeral agents

Agents keep no fleet database and no ordinary job logs on devices. A remote
device holds only the small install config the master wrote (master URL, join
token, name); running jobs and terminal sessions live in memory only. The only
other thing an agent holds is the listener of a direct copy in progress, which
lives for one file. Every job, service and terminal an agent starts is its own
child and ends with it. On restart the agent re-registers with the master.

Jobs belong to the agent process, not to the connection. If the stream drops or
the master restarts, jobs keep running and the agent buffers their output up to
a bounded limit, then resends whatever the master is missing on reconnect; if
more than the buffer was produced, the log notes the gap. A job is marked
abandoned only when the agent comes back without it, which means the agent
process itself was restarted. Terminal sessions are likewise owned by the agent
process, not the connection; they survive a stream drop and end when closed
explicitly, when the shell exits, or when the agent exits.

**Master grace period.** An agent that cannot reach the master for longer than
the grace period (Settings, 5 minutes by default, at least 1 minute) stops
every job, service and terminal it started and exits. The clock starts when
the agent starts too, so an agent that never reaches the master also exits.
When the master is back, the lifecycle loop reinstalls the agent over SSH, the
missing jobs are recorded as abandoned ("agent exited: away from the master
for more than 5m0s") and the reconciler starts services that should be running.
A shorter outage changes nothing: the agent reconnects and jobs carry on.

## Agent lifecycle

The master owns every remote agent's lifecycle. An agent does not restart,
update or reinstall itself; it is a plain process that connects, does work,
and exits if the master refuses it as incompatible.

**Deploy agent** in the dashboard records the device's SSH details and runs
the install script over SSH. The script is safe to repeat: it copies the right
build for the device's CPU (`amd64`, `arm64` or 32-bit `arm`, all embedded in
the master), preserves existing operator settings while updating master-owned
fields, verifies size and a checksum, stages and swaps the binary atomically
with rollback on failure, and starts it if it is not running. Everything lives
in `/tmp/gloski`: the binary, its config, a small rolling log and a PID file.

From then on a loop in the master checks every deployed device periodically and
runs that same script when:

- the agent has been disconnected beyond a grace period. This covers a crash,
  a reboot, a wiped `/tmp` and an agent that exited as incompatible;
- the agent is connected but is not the master's build, and has no running
  ad-hoc jobs or tasks. Services do not hold back an update: they stop with
  the old agent and the reconciler starts them on the new one. This is how
  agents are updated after the master is rebuilt.

Failed attempts back off progressively and are retried later. The reason for
the last failure is stored on the deployment and shown on the device, for
example "cannot reach host over SSH", "refused SSH login" or "SSH host key
changed"; the last one has a **Trust new key** button.

- **Stop** tells the agent to exit and marks the device stopped, so the loop
  leaves it alone until you start it.
- **Start** and **Restart** run the install script now and force a restart.
- **Remove device** makes a connected agent delete its own install; for an
  offline device the master removes it over SSH.

On a tailnet with Tailscale SSH enabled, the master needs **no SSH key**: the
SSH client offers "none" authentication first and Tailscale authenticates the
connection by tailnet identity. That is the rescue path when an agent is down
and the master has no key configured. If Tailscale SSH is off on a device, keys
are still supported: `GLOSKI_MASTER_SSH_KEY_FILE`, `~/.ssh/id_ed25519`,
`id_ecdsa`, `id_rsa`, or a running `ssh-agent`.

## Master-owned state

The master database stores devices, deployments, jobs,
scripts and managed services, device actions,
and saved master settings. Live device stats, check results and metric samples
are kept in memory. Job output is streamed from the agent over gRPC and
persisted by the master in one file per job, so it survives agent restarts.

## Local agent lifecycle

The master starts `gloski-agent` as a child process (no shell). If it exits
unexpectedly, master logs it and restarts it with backoff; the dashboard stays
up. On master shutdown, the child is terminated first. Set
`GLOSKI_MASTER_LOCAL_AGENT=false` to disable it.

## Quick start

Build once, then run the single binary anywhere:

```bash
make build
./bin/gloski
```

That opens the dashboard on `http://127.0.0.1:8080` and keeps all state in
`./data`. The dashboard and the agent builds are embedded in `bin/gloski`, so
the binary needs no files beside it.

To change the basics before the dashboard can start, use the built-in wizard:

```bash
./bin/gloski setup        # data directory, listen address, dashboard and agent ports
```

It writes `<data_dir>/config.json`; every later run finds that file
automatically. Flags work too: `./bin/gloski -data /srv/gloski -port 1234`.
The config file holds only what the master needs before the dashboard can
start: `data_dir`, `host`, `port`, `master.agent_grpc_port`, `master.web_dir`,
`master.local_agent`, and optional `api_key` / `jwt_public_key_file`.
Everything that can change while the master runs is edited in **Settings** in
the dashboard, which stores it in the master's SQLite database and applies it
at once: log level, observability, offline timeout, heartbeat interval, deploy
timeout, agent grace period, remote agent URL, SSH key file, allowed origins,
probes and direct device-to-device transfers.

To start at login on a machine with systemd:

```bash
./bin/gloski service install -now
```

This writes `~/.config/systemd/user/gloski.service`, points it at the current
binary and config, and enables it. `gloski service uninstall` removes it.
`make start` and `make stop` do the equivalent for local development (build,
run on port 1234, stop).

Open the dashboard, choose **Deploy agent**, pick a tailnet peer, and provide
the SSH user. No key is needed when the peer offers Tailscale SSH; otherwise
keys come from `SSH_AUTH_SOCK` or `~/.ssh/id_*`. When Tailscale is absent, set
**Remote agent URL override** on the Settings page so deployed agents know
where to dial.

## Configuration

The master reads, in order: built-in defaults, `<data_dir>/config.json` when
present, environment variables, then command-line flags. `gloski setup` is
only a convenient way to write that file; it is never required.

**Pinned settings.** An older config file, or an environment variable, may
still set one of the live settings. That value wins at every start and the
setting is *pinned*: Settings shows it read-only with its source (the variable
name or the config file path), and the API refuses to change it. A config
file value equal to the built-in default does not pin, because older
`gloski setup` runs wrote every field. Remove the line or variable and restart
to edit it in the dashboard again. Old config files are always read; unknown
or moved fields never stop the master.

Startup-only fields that are not on the Settings page include `mode`,
`shutdown_timeout`, `shell`, `allowed_paths`, `tailscale.socket`,
`master.web_dir`, `master.local_agent`, `master.agent_grpc_port`,
`master.join_token`, `master.local_agent_name`, `master.agent_binary`,
`api_key`, `jwt_public_key_file`, and the agent-side `agent.*` fields.

| Variable | Default | Description |
|----------|---------|-------------|
| `GLOSKI_MODE` | `master` | `gloski` runs as master by default |
| `GLOSKI_HOST` / `GLOSKI_PORT` | `127.0.0.1:8080` | Dashboard HTTP listener |
| `GLOSKI_DATA_DIR` | `./data` | DB, tokens, agent socket, `known_hosts`, `backups`, `logs.db`, `job-logs` |
| `GLOSKI_LOG_LEVEL` | `info` | Log verbosity (`debug`, `info`, `warn`, `error`; also editable live in Settings) |
| `GLOSKI_OBSERVABILITY` | `full` | Instrumentation level: `full` (all requests, spans, headers, debug), `normal` (actions/failures) or `lean` (minimal); also editable live in Settings |
| `GLOSKI_SHELL` | system shell | Shell used for jobs and terminal sessions |
| `GLOSKI_SHUTDOWN_TIMEOUT` | `5` | Seconds allowed for a clean shutdown |
| `GLOSKI_MASTER_WEB_DIR` | (embedded) | Optional dashboard directory; set only to serve a build from disk instead |
| `GLOSKI_MASTER_JOIN_TOKEN` | generated | Agent enrollment token |
| `GLOSKI_MASTER_DEVICE_TIMEOUT` | `45` | Seconds without a heartbeat before marking a device offline (also editable live in Settings) |
| `GLOSKI_MASTER_HEARTBEAT_INTERVAL` | `10` | Idle agent heartbeat interval in seconds (also editable live in Settings; agents pick it up when they next connect) |
| `GLOSKI_MASTER_DEPLOY_TIMEOUT` | `120` | SSH deployment timeout in seconds (also editable live in Settings) |
| `GLOSKI_MASTER_AGENT_GRACE` | `300` | Seconds an agent may go without the master before it stops everything it started and exits (also editable live in Settings) |
| `GLOSKI_MASTER_LOCAL_AGENT` | `true` | Run the supervised local agent on the master host |
| `GLOSKI_MASTER_LOCAL_AGENT_NAME` | hostname | Override display name for the master device |
| `GLOSKI_MASTER_AGENT_BINARY` | next to master | Agent binary used only when the master was built without embedded agents |
| `GLOSKI_MASTER_SSH_KEY_FILE` | (none) | Optional SSH key when Tailscale SSH is not enabled on a device (also editable live in Settings) |
| `GLOSKI_MASTER_AGENT_GRPC_PORT` | `9090` | Remote agent gRPC port |
| `GLOSKI_MASTER_AGENT_GRPC_URL` | auto | Override the agent-facing gRPC URL (required when Tailscale is absent; also editable live in Settings) |
| `GLOSKI_TAILSCALE_SOCKET` | auto | tailscaled LocalAPI socket |
| `GLOSKI_API_KEY` | (none) | Optional dashboard user auth |
| `GLOSKI_JWT_PUBLIC_KEY` / `_FILE` | (none) | Optional PEM RSA public key (or path) for JWT auth |
| `GLOSKI_ALLOWED_ORIGINS` | (none) | Comma-separated extra origins allowed to call the API; `*` disables the check (also editable live in Settings) |
| `GLOSKI_PROBES` | (none) | JSON array of native probes: `kind` (`tcp`, `http`, `dns`, `tls`), `target`, optional `accepted`, `interval` (default `5m`), `timeout` (default `5s`, capped at `9s`), `skip_verify` (also editable live in Settings) |

Agent-side variables are normally set by the master when it starts or installs
an agent: `GLOSKI_AGENT_MASTER_URL`, `GLOSKI_AGENT_JOIN_TOKEN`,
`GLOSKI_AGENT_NAME`, `GLOSKI_AGENT_HEARTBEAT_INTERVAL`, `GLOSKI_AGENT_DEPLOY_ID`
and `GLOSKI_AGENT_IS_MASTER`; the installer also sets the install directory and
log file. Exact defaults and their source are in
[implementation-notes.md](implementation-notes.md).

## Logs and health

Everything the master and the agents log is kept in `<data_dir>/logs.db` and
read through `GET /api/logs` (see [HTTP API](http-api.md)). Each line has a
level, the device it is about, and, when a dashboard action caused it, that
action's trace ID. The same lines are still written as text:

- Master log: wherever stdout of `gloski` is redirected.
- Local agent log: `<data_dir>/local-agent.log`.
- Remote agent log: `/tmp/gloski/agent.log` on the device. An agent that
  cannot reach the master can only be read here.
- Master log lines starting `lifecycle:` say when and why the master installed
  an agent, and why an attempt failed.

`logs.db` is separate from `master.db`, is not part of the nightly backup, and
can be deleted while the master is stopped. `GLOSKI_LOG_LEVEL` (and the live
setting) applies to the master; an agent uses the level in its own config.

The **Health** page and the other health surfaces (dashboard strip, fleet
check matrix, device conditions, the diagnosis dialog) follow one rule: every
failing row shows why (a stable reason code), since when, and a button that
actually performs the fix it names — start or restart the agent, diagnose,
trust the new SSH host key, jump to the pinned setting, run maintenance,
copy the exact command to run, open the matching logs, or re-run the probe.
Device conditions and the overview events timeline are computed from what the
master already knows; opening them never probes the device. On **Devices**,
each managed device's line shows wanted state (deployment running or stopped)
against actual state (connected, or the plain offline reason).

## Backups and restore

Maintenance snapshots `master.db` and `master-join-token` into
`<data_dir>/backups/<timestamp>/`, keeping the last 7. Master health reports
whether the newest snapshot is restorable, not just whether its directory
exists.

To restore, stop the master first, then run:

```sh
gloski -restore 2026-01-02-030405
```

The argument is a snapshot name or an explicit path to a backup directory.
Restore checks that both files exist and runs `PRAGMA quick_check` on a copy
before touching the live state. It stages the copy inside the data directory
and keeps the previous database and join token in `<data_dir>/.pre-restore-*`
until the master has booted with the restored files. The master holds an
exclusive lock on `<data_dir>/master.lock`, so restore refuses to run while the
master is up.

The master checks the local agent's session periodically. If it stays
unhealthy, the master kills the child process and starts a new one with
backoff. Remote agents reconnect to the master on their own.

## Security

Keep the dashboard on the tailnet and use `tailscale serve` for HTTPS, or put it
behind a reverse proxy that enforces a login. The agent gRPC port is h2c and
binds every local address (LAN, bridges and Tailscale), so only run the master
on networks you trust. Host keys are trusted on first use and stored in
`<data_dir>/known_hosts`.

The master rejects writes and WebSocket handshakes whose `Origin` does not match
the request, so another website cannot drive the dashboard through your
browser. Behind a reverse proxy, either forward the original `Host` header (or
set `X-Forwarded-Host`), or list the public origin in `GLOSKI_ALLOWED_ORIGINS`.
`nginx` does not forward `Host` by default: add `proxy_set_header Host $host;`.
JSON endpoints require `Content-Type: application/json`.
