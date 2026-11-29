# HTTP API

The browser talks only to the master. Device calls
(`/api/devices/{id}/api/*`) are translated into gRPC commands on that device's
agent stream. Web routes are in [frontend.md](frontend.md); agent transport is
described in [backend.md](backend.md).

Base URL: the dashboard origin, for example `http://127.0.0.1:8080`.

## Authentication

Auth is off unless `GLOSKI_API_KEY` or a JWT public key is configured. When it
is on, every route marked **auth** below accepts either:

- `X-API-Key: <key>`, or `?api_key=<key>`
- `Authorization: Bearer <jwt>`, or `?token=<jwt>`

`GET /api/health`, `GET /api/tower/info` and the SPA are always public.
Authentication failures are rate limited to 10 per minute per client IP and
return `429` with `Retry-After: 60`.

Known gap: the dashboard client does not send the API key yet (see
`AGENTS.md`).

## Response shapes

The API uses three shapes, sometimes in the same feature. The endpoint tables
say which one applies.

| Name | Body |
|---|---|
| **raw** | The payload itself, for example `{"jobs":[...]}` |
| **wrapped** | `{"success":true,"data":<payload>}` |
| **error** | `{"success":false,"error":"plain message"}` |

JSON request bodies must use `Content-Type: application/json`; anything else
returns `415`. Writes are same-origin only; set `GLOSKI_ALLOWED_ORIGINS=*` to
disable that check behind a proxy that rewrites `Host`.

The SPA fallback knows the browser's routes. A known route returns `200` with
`index.html`; an unknown extensionless path returns `404` **with the SPA body**
so the browser can render its own not-found page. Missing assets and unknown
`/api/*` paths return `404` without the SPA.

## Request logs and tracing

The dashboard sends `X-Request-ID` on every API call. The master copies it into
the response header and uses it as the **trace ID**: it is on the `api` log line
for the call, on every command the master sends to an agent because of it, and
on the lines the agent writes while handling that command. Asking
`GET /api/logs?trace=<id>` therefore returns the whole story of one click,
across the master and the device.

The `api` line carries `method`, `path`, `status`, `ms`, the device ID for
device routes, and capped JSON request/response bodies (`req`, `res`). Values
of fields named like tokens, passwords or keys are replaced with `[redacted]`;
file downloads, uploads and WebSocket traffic are never included in a body.
Reads are logged at `debug`, writes at `info`, `4xx` at `warn` and `5xx` at
`error`, so `GLOSKI_LOG_LEVEL=debug` shows the full flow. In the browser, the
same id appears in the console arrows (`[gloski] ->` and `<-`).

## Logs

Route is **auth**.

| Method | Path | Query | Response |
|---|---|---|---|
| `GET` | `/api/logs` | `device` (device ID), `source` (`master` \| `agent`), `level` (lowest level to return: `debug`, `info`, `warn`, `error`), `trace`, `q` (text in the message or attributes), `before` (return lines older than this `id`), `limit` (default 200, max 1000) | wrapped `{"logs":[LogEntry]}`, newest first |

A `LogEntry` has `id`, `time`, `level`, `source`, optional `device_id` and
`trace`, `msg`, and `attrs` (the remaining attributes as a JSON object, for
example `kind`, `request`, `job`, `exit_code`, `error`). Master and agent lines
are in the same list. Agent lines arrive in batches every 2 seconds, so they
can trail the master's by a moment. Lines are kept for 7 days, up to 500,000.

## Common errors

| Status | Meaning |
|---|---|
| `400` | Bad body, failed validation, or the operation is not allowed |
| `401` | Auth is configured and missing or invalid |
| `403` | Cross-origin write or WebSocket handshake rejected |
| `404` | Device, deployment, job or path not found |
| `413` | Upload exceeds 8 GiB |
| `415` | JSON body without `application/json` |
| `429` | Too many failed auth attempts |
| `500` | Master-side failure |
| `502` | The device's agent is not connected or did not answer |

Errors are always the **error** shape.

## Public endpoints

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/health` | raw `{"status":"ok"}` |
| `GET` | `/api/tower/info` | wrapped object: `mode`, `name`, `version`, `started_at`, `devices`, `online`, `heartbeat_interval`, `device_timeout`, `deploy_timeout`, `log_level`, optional `last_maintenance_at`/`last_maintenance_error`, `port`, `deploy_available`, `agent_builds`, `tailscale_available`, `tailscale_socket` |
| `PATCH` | `/api/tower/settings` | **auth**. Body: optional `log_level`, `device_timeout`, `deploy_timeout`; persists overrides in `tower_settings` and applies live; returns updated tower info |
| `POST` | `/api/tower/maintenance` | **auth**. Runs pruning and master DB + join-token backup immediately; returns `{"last_maintenance_at": "..."}` |

## System

All routes are **auth**.

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/system/self-test` | wrapped `SelfTestResult`: `status` (`ok`, `warning`, `critical`), ordered `lines` (`key`, `section`, `title`, `status`, `summary`, optional `detail`), `generated_at` |

`section` is one of `Data & storage`, `Agents & builds` or `Other`; lines stay
in a stable order and the UI groups them by this field.

The self-test only reads state; its one write is a probe file in the data
directory that is deleted in the same call. Checks that cannot apply yet
(log files) are present with status `skipped` and do not affect the
overall status.

## Fleet and deployments

All routes are **auth**.

| Method | Path | Body / query | Response |
|---|---|---|---|
| `GET` | `/api/dashboard` | — | wrapped `devices`, `online`, `offline`, `verdict` (counts), `issues`, `check_matrix`, `recent_jobs`, `generated_at` |
| `GET` | `/api/fleet/ws` | — | WebSocket, see below |
| `GET` | `/api/devices` | — | wrapped `{"devices":[Device]}` |
| `POST` | `/api/devices/deploy` | `name`, `host`, `user`, `ssh_port`, `agent_port` | wrapped `Deployment`; `400` when the master has no builds or validation fails |
| `GET` | `/api/devices/{id}` | — | wrapped `Device` |
| `DELETE` | `/api/devices/{id}` | — | wrapped `{"removed":true}`; `400` for the master device while its local agent runs |
| `POST` | `/api/devices/{id}/start` | — | wrapped `{"pid":"...","status":"running"}`; installs over SSH now |
| `POST` | `/api/devices/{id}/stop` | — | wrapped `{"stopped":<bool>,"status":"stopped"}`; `400` when offline and not deployed over SSH |
| `POST` | `/api/devices/{id}/trust-host` | — | forgets the stored SSH host key, then starts; same response as start |
| `POST` | `/api/devices/{id}/diagnose` | — | wrapped `Diagnosis`: `device_id`, `device`, `status`, `headline`, `advice`, `steps`, `generated_at`; `404` when the device does not exist |
| `GET` | `/api/devices/{id}/actions` | — | wrapped `{"actions":[DeviceAction]}`, newest first, at most 20 |
| `POST` | `/api/devices/{id}/actions/{actionId}/undo` | — | wrapped `{"undone":true}`; `400` when the action is not reversible or was already undone |
| `PATCH` | `/api/devices/{id}/policy` | `on_disconnect` (`keep_running` \| `stop_after_grace`), `disconnect_grace_sec` | wrapped `Device`; pushes the updated policy to a connected agent immediately |
| `GET` | `/api/devices/{id}/history` | `metric` (empty = all), `range` (default `1h`, capped at `1h`), `limit` | wrapped `{"samples":[MetricSample],"metric":"...","range":"1h0m0s"}`; `400` for a bad range or limit, `404` for an unknown device |
| `GET` | `/api/deployments` | — | wrapped `{"deployments":[Deployment]}` |
| `GET` | `/api/deployments/{id}` | — | wrapped `Deployment` |
| `GET` | `/api/tailnet/peers` | — | wrapped `available`, `backend_state`, `self`, `peers`; `available:false` plus `error` when tailscaled is unreachable |

### Scripts and services

All routes are **auth**.

| Method | Path | Body / query | Response |
|---|---|---|---|
| `GET` | `/api/scripts` | optional `device_id` | wrapped `{"scripts":[Script]}` |
| `POST` | `/api/scripts` | `name`, `kind` (`task` \| `service`), `command`, `cwd`, `stop_command`, `schedule`, `enabled`, `restart_policy`, `kill_on_agent_exit`, `on_disconnect`, `timeout_sec`, `confirm_before_run`, `exclusive`, `params`, `device_ids` | wrapped `Script`; `400` on validation error |
| `GET` | `/api/scripts/{id}` | — | wrapped `Script`; `404` when missing |
| `PATCH` | `/api/scripts/{id}` | same fields as `POST` | wrapped `Script` (syncs `targets` while keeping existing desired state) |
| `DELETE` | `/api/scripts/{id}` | — | wrapped `null`; cancels any active jobs on connected targets |
| `POST` | `/api/scripts/{id}/run` | optional `device_ids`, `command`, `cwd`, `params` | wrapped `{"results":[RunResult]}` (one per target; offline or exclusive-blocked devices return `offline` / `skipped`) |
| `PATCH` | `/api/scripts/{id}/targets/{deviceId}` | `command_override`, `cwd_override` | wrapped `Target`; sets per-device command/cwd overrides |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/start` | — | wrapped `Target`; `502` with offline reason when device is offline |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/stop` | — | wrapped `Target` |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/restart` | — | wrapped `Target`; `502` with offline reason when device is offline |

`verdict` counts matrix blocks as `ok`, `warning`, `critical` and `unknown`.
These are counts, not a score; stale and never-run blocks are `unknown`.

`CheckMatrix` has `groups` (ordered column names) and `rows` (one per device,
critical rows first). Each row has `device_id`, `device_name`, `device_status`
and `cells`, one per group; a cell holds `checks`, one block per known check ID.
A block has `check_id`, `status`, `summary`, `stale`, `ran_at` and optional
`details`. Every device also gets built-in blocks for Connectivity, Health,
Agent and Jobs, computed from the dashboard's own facts so the matrix is useful
even with no saved checks. A device with no stored result gets an `unknown`
block, and stale results keep their status with `stale: true`; neither is
rendered as a failure.

A `DeviceAction` has `id`, `device_id`, `kind`, `target`, `from`, `to`, `result`
(`ok` or `failed`), optional `error`, `undoable`, optional `undone_at` and
`created_at`. Kinds today are `agent_start`, `agent_stop`, `agent_restart`,
`trust_host` and `undo`. Only successful agent start/stop/restart actions are
undoable, because the master knows the previous wanted state; a trust-host
change is logged but cannot be reversed.

A `MetricSample` has `device_id`, `metric`, `ts` and `value`. Samples are
recorded by the master from heartbeats, at most once every ten seconds per
device and metric within a rolling 1-hour window; the chart metrics are `cpu`,
`memory`, `swap`, `load1`, `network_rx`, `network_tx` and `disk:<mount_point>`
(percent used). Results are ordered oldest first, so they can be passed
straight to a chart.

Device and Deployment objects exclude internal credentials (`token`, `machine_id`)
from JSON responses.

`Diagnosis.steps` is ordered from the master outwards: `deployment`, `tailscale`,
`ssh`, `login`, `install`, `process`, `agent`, `build`. Links that do not apply
are omitted when the agent is already connected (the answer is already known),
or present with status `skipped` when a chain stops early; skipped is never
counted as a failure. Each step has `key`, `title`, `status`, `summary` and optional
`detail` (raw error) and `advice`. `status` is `ok`, `warning`, `critical` or
`skipped`. The first critical step's summary becomes the top-level `headline`.

## Device endpoints

All routes are **auth**. `{id}` is the device ID. An offline device returns
`502` for commands that need the stream; stored data such as job lists still
works.

### Stats and processes

| Method | Path | Query | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/system/stats` | — | raw `Stats` from the last heartbeat |
| `GET` | `/api/devices/{id}/api/system/stats/ws` | — | WebSocket: one `Stats` JSON object every 2 seconds |
| `GET` | `/api/devices/{id}/api/system/processes` | `limit` (default 20), `sort` = `cpu` (default), `memory`, `pid` | raw `[Process]` from the agent |

### Services and containers

The agent uses the device's own `systemctl` and Podman CLI. Names
are validated on the agent before any command runs; `start`, `stop` and
`restart` use a 20-second deadline. No shell interpolation is involved.

| Method | Path | Body | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/services` | — | wrapped `[SystemdUnit]` (`unit`, `load`, `active`, `sub`, `description`), failed and inactive first |
| `POST` | `/api/devices/{id}/api/services/{unit}/{op}` | — | wrapped `{"unit":...,"op":...}`; `op` is `start`, `stop` or `restart` |
| `GET` | `/api/devices/{id}/api/containers` | — | wrapped `[ContainerInfo]` from `podman ps -a --format json`, stopped first |
| `POST` | `/api/devices/{id}/api/containers/{name}/{op}` | — | wrapped `{"name":...,"op":...,"runtime":...}`; `op` is `start`, `stop` or `restart` |

An invalid operation returns `400`. A CLI failure returns `502` with the
device's own error text (for example a Podman permission error).

### Jobs

| Method | Path | Body | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/jobs` | — | raw `{"jobs":[Job]}`; newest 200 |
| `POST` | `/api/devices/{id}/api/jobs` | `command` (required), `cwd`, optional `detach`, `stop_command`, `on_disconnect` | raw `Job`; `400` when `command` is blank. Use `/api/scripts/{id}/run` for script jobs |
| `GET` | `/api/devices/{id}/api/jobs/{jobId}` | — | raw `Job` |
| `GET` | `/api/devices/{id}/api/jobs/{jobId}/logs` | `mode` (`tail` \| `before` \| `after`, default `tail`), `offset`, `limit` | raw `{"text":..., "start_offset":..., "end_offset":..., "total_bytes":..., "has_more_before":..., "has_more_after":...}` |
| `POST` | `/api/devices/{id}/api/jobs/{jobId}/stop` | — | wrapped `null` |
| `DELETE` | `/api/devices/{id}/api/jobs/{jobId}` | — | wrapped `null` |

A job ID from another device returns `404`. Job fields and statuses are in
[data-model.md](data-model.md).

### Files

| Method | Path | Body / query | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/files` | `path` (default `~`) | raw `{"path":"...","entries":[FileEntry]}` |
| `DELETE` | `/api/devices/{id}/api/files` | `path` | wrapped `null` |
| `GET` | `/api/devices/{id}/api/files/read` | `path`, `text=1` | raw `{"content":"...","path":"..."}`; text only, 10 MB limit; `text=1` also returns files that contain a NUL byte |
| `GET` | `/api/devices/{id}/api/files/download` | `path` | binary; supports `Range`; media is inline, everything else attachment |
| `POST` | `/api/devices/{id}/api/files/write` | `path`, `content` | wrapped `null`; JSON body limited to 32 MiB |
| `POST` | `/api/devices/{id}/api/files/mkdir` | `path` | wrapped `null`; creates parents |
| `POST` | `/api/devices/{id}/api/files/rename` | `old_path`, `new_path` | wrapped `null`; destination must not exist |
| `POST` | `/api/devices/{id}/api/files/upload` | multipart: `path` part, then `file` part | raw `{"filename":"...","size":<bytes>}`; up to 8 GiB |

`FileEntry` has `name`, `path` (tilde form under the home directory), `type`
(`file` or `directory`), `size`, `modified`, `permissions`.

Contents move over HTTP on the agent port, not the gRPC stream. An upload
replaces its target only when the whole body arrived, so a failed transfer
leaves the old file in place. Only images, audio, video and PDF are served
inline; SVG and HTML are downloads on purpose.

### Terminal

`GET /api/devices/{id}/api/terminal?cwd=...&cols=80&rows=24&session=<id>&title=...`
upgrades to a WebSocket. Supplying `session` attaches to a live PTY; sessions
are owned by the device, not by a browser.

- Client to master: text frames are keystrokes. A 5-byte binary frame is a
  resize: `[0x01, cols_hi, cols_lo, rows_hi, rows_lo]`.
- Master to client: binary frames are PTY output. On attach the agent first
  replays up to 128 KB of recent output.
- Every browser attached to a session receives the same output, and any of
  them can type into it. Closing one browser's socket removes only that
  viewer: the PTY keeps running until it is closed explicitly or the shell
  exits.
- `GET /api/devices/{id}/api/terminals` lists live sessions with their shared
  title and start time. `POST /api/devices/{id}/api/terminals/{sessionId}/close`
  ends one for every browser.
- The socket fails with `502` before the upgrade when the agent is offline.

## WebSockets

All WebSocket handshakes go through the same origin check as writes.

**Fleet** (`/api/fleet/ws`) is the global dashboard WebSocket. It accepts text
JSON subscription frames (`{"action":"subscribe"|"unsubscribe","topics":["fleet:stats","stats:<deviceId>","jobs:<deviceId>","job_logs:<jobId>","scripts"]}`)
and sends text JSON events:

1. `{"type":"snapshot","devices":[Device]}` immediately on connect.
2. `{"type":"devices","devices":[Device]}` only when fleet membership, status, deployment, or policy changes (never on routine heartbeats).
3. `{"type":"notification", ...}` globally.
4. `{"type":"script.updated"|"script.deleted", ...}` only to `scripts` subscribers.
5. `{"type":"device.stats","device_id":"...","stats":Stats}` only to `stats:<deviceId>` or `fleet:stats` subscribers (immediately on subscribe, and every 2 seconds from connected agents while subscribed; reverts to default 10-second idle heartbeats when unsubscribed).
6. `{"type":"job.updated"|"job.deleted", ...}` only to `jobs:<deviceId>` subscribers.
7. `{"type":"job.log","job_id":"...","delta":{"start_offset":...,"end_offset":...,"data":...}}` only to `job_logs:<jobId>` subscribers.

A slow client is dropped rather than stalling heartbeats. The server pings
every 25 seconds and expects a pong within 60 seconds.

**Stats** (`.../stats/ws`) remains available as a fallback endpoint sending cached
`Stats` every 2 seconds.

## Agent transport port

The agent TCP port (`9090` by default, Tailscale addresses only unless
`GLOSKI_MASTER_AGENT_GRPC_HOST` is set) carries two protocols on one listener:
gRPC h2c for agents, and plain HTTP for `GET /healthz` → `ok`. The master's own
agent uses the Unix socket `<data_dir>/agent.sock` instead. This port is not
part of the browser API.
