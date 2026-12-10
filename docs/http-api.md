# HTTP API

The browser talks only to the master. Device calls
(`/api/devices/{id}/api/*`) are translated into gRPC commands on that device's
agent stream. Web routes are in [frontend.md](frontend.md); the agent-side
transport port is described at the end of this page.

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
| **error** | `{"success":false,"error":"plain message","code":"agent_offline"}`; `code` is present when the failure has a known cause (see Error codes) |

JSON request bodies must use `Content-Type: application/json`; anything else
returns `415`. Writes are same-origin only; add origins under Settings, Allowed origins (or
`GLOSKI_ALLOWED_ORIGINS`), or use `*` to disable that check behind a proxy that
rewrites `Host`.

The SPA fallback knows the browser's routes. A known route returns `200` with
`index.html`; an unknown extensionless path returns `404` **with the SPA body**
so the app loads and redirects to the dashboard. Missing assets and unknown
`/api/*` paths return `404` without the SPA.

## Request logs and tracing

The dashboard sends `X-Request-ID` on every API call. The master copies it into
the response header and uses it as the **trace ID**: it is on the `api` log line
for the call, on every command the master sends to an agent because of it, and
on the lines the agent writes while handling that command. Asking
`GET /api/logs?trace=<id>` therefore returns the whole story of one click,
across the master and the device.

The `api` line carries `method`, `path`, the matched `route` pattern, `status`,
`ms`, the device ID for device routes, and capped JSON request/response bodies
(`req`, `res`). It also records the caller: direct `ip`, `client_ip` (only from
a loopback peer), `client` (`X-Gloski-Client`, sent as `web:<area>` by the
dashboard), `user`, `auth` (kind only), `ua`, `ref`, `host`, a redacted `query`,
and `bytes_in` / `bytes_out`. Values of fields named like tokens, passwords or
keys are replaced with `[redacted]`; file contents, uploads and WebSocket
traffic are never included in a body. Reads are logged at `debug`, writes at
`info`, `4xx` at `warn` and `5xx` at `error`.

Every successful request also produces a `span` line with `span_kind="span"`,
`span_id`, `parent_span_id`, `op`, `ms` and `status`. At the default
`observability_level=full`, reads and their spans are captured too; at `normal`
only actions and failures are, and at `lean` spans and caller capture are off.
In the browser, the trace id appears in the console arrows (`[gloski] ->` and
`<-`).

## Logs

Route is **auth**.

| Method | Path | Query | Response |
|---|---|---|---|
| `GET` | `/api/logs` | `device` (device ID), `source` (`master` \| `agent`), `level` (lowest level to return: `debug`, `info`, `warn`, `error`), `trace`, `kind` (`log` or `span`), `span_id`, `code` (error code, exact match), `q` (text in the message or attributes), `before` (return lines older than this `id`), `after` (return lines newer than this `id`, oldest first, for live refresh), `limit` (default 200, max 1000) | wrapped `{"logs":[LogEntry]}`, newest first (oldest first with `after`) |

A `LogEntry` has `id`, `time`, `level`, `source`, optional `device_id`,
`trace` and `code`, `msg`, `kind` (`log` or `span`), `span_id`, and `attrs` (the remaining
attributes as a JSON object, for example `request`, `job`, `exit_code`,
`error`). Master and agent lines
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

## Error codes

A failure with a known cause carries a stable snake_case `code`: in the error
body next to `error`, as the `code` attribute on the `api` log line and its
span, and on lifecycle log lines. The Logs page filters by it
(`/logs?code=<code>`). Each code is defined with a comment in the master's
error-code package; the path is in [implementation-notes.md](implementation-notes.md).

| Code | Meaning |
|---|---|
| `agent_offline` | The device's agent is not connected |
| `agent_timeout` | The agent did not answer in time |
| `agent_error` | The agent answered with an error |
| `agent_rejected` | The master refused the agent (incompatible version or join refused) |
| `agent_not_connected` | A deploy or repair finished but the agent never connected |
| `file_not_found` | The path does not exist on the device |
| `permission_denied` | The agent's user may not read or change the path |
| `file_exists` | A copy or move target exists and the request gave no `conflict` choice (`409`, `data.conflicts` lists the names) |
| `copy_into_itself` | A folder would be copied or moved into itself or one of its subfolders |
| `protected_path` | A delete, rename, move, or copy destination is a protected system directory or below one (`/tmp` contents are allowed) |
| `path_not_allowed` | The path is outside the device's allowed roots |
| `file_too_large` | The file is too large to open in the editor |
| `binary_file` | The editor refused a file that looks binary |
| `transfer_timeout` | The agent did not fetch or send the file in time |
| `transfer_failed` | A file transfer broke off |
| `peer_unreachable` | In a copy between devices the target could not connect to the source directly; recorded as the reason the master path was used, not a failure |
| `special_file_skipped` | A copy left out a device, pipe or socket |
| `file_op_cancelled` | A copy or move between devices was cancelled |
| `deploy_no_master_url` | No address to give agents (no Tailscale, no remote agent URL) |
| `deploy_no_builds` | The master has no agent build for the device |
| `deploy_invalid` | Deploy request failed validation |
| `deploy_failed` | Installing or starting the agent over SSH failed |
| `not_deployed` | The device was not deployed by the master, so it has no SSH details |
| `ssh_unreachable` | The SSH port cannot be reached |
| `ssh_auth_failed` | SSH login was refused |
| `ssh_host_key_changed` | The device's SSH host key differs from the stored one |
| `ssh_key_unreadable` | The configured SSH key file cannot be read or parsed |
| `install_dir_not_writable` | The agent install directory on the device is not writable |
| `setting_pinned` | The setting is fixed by the config file or environment |
| `setting_invalid` | The setting value is out of range or malformed |

Health checks use further codes for the problem each one reports:
`tailscale_down`, `tailscale_api_unreachable`, `tailscale_dns_unknown`,
`agent_url_missing`, `agent_url_not_local`, `data_dir_not_writable`,
`tailnet_peer_offline`, `agent_not_root`, `database_unhealthy`,
`join_token_missing`, `low_disk_space`, `backup_stale`, `master_agent_down`,
`agent_builds_missing`, `maintenance_failed`, `log_store_unavailable`.
Dashboard issues and device conditions use `high_cpu`, `high_memory`,
`task_failed`, `task_abandoned`, `agent_stopped`, `agent_install_pending`
and `check_results_unavailable` as their `reason`.

## Public endpoints

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/health` | raw `{"status":"ok"}` |
| `GET` | `/api/tower/info` | wrapped object: `mode`, `name`, `version`, `started_at`, `devices`, `online`, `heartbeat_interval`, `device_timeout`, `deploy_timeout`, `agent_grace`, `log_level`, `observability_level`, `agent_grpc_url`, `agent_grpc_url_effective`, `agent_grpc_url_error`, `ssh_key_file`, `allowed_origins`, `probes`, `direct_transfers`, `pinned`, `listen_addr`, `data_dir`, `config_file`, `local_agent`, `agent_grpc_port`, `web_source`, optional `last_maintenance_at`/`last_maintenance_error`, `port`, `deploy_available`, `agent_builds`, `tailscale_available`, `tailscale_socket` |
| `PATCH` | `/api/tower/settings` | **auth**. Body: any of `log_level`, `observability_level` (`full`, `normal`, `lean`), `device_timeout`, `deploy_timeout`, `agent_grpc_url`, `agent_grace` (seconds, 60 to 86400; how long an agent may go without the master before it stops everything and exits, pushed to connected agents at once), `heartbeat_interval` (seconds, 2 to 300 and shorter than `device_timeout`; agents pick it up when they next connect), `ssh_key_file` (checked readable; empty means ssh-agent, `~/.ssh` keys, then key-less Tailscale SSH), `allowed_origins` (list; refused if it would block the request's own origin), `probes` (list of probe definitions; results of removed probes are deleted), `direct_transfers` (boolean, default `true`; `false` sends every copy between devices through the master). Only the keys sent are validated. Persists in `tower_settings` and applies live; returns updated tower info. `400` with `code: "setting_pinned"` when a key is pinned, `code: "setting_invalid"` when a value is refused |
| `POST` | `/api/tower/maintenance` | **auth**. Runs pruning and master DB + join-token backup immediately; returns `{"last_maintenance_at": "..."}` |

**Pinned settings.** A setting given in the config file (with a value other
than the built-in default) or in its `GLOSKI_` environment variable is pinned:
the file or environment wins over the database at every start.
`pinned` in tower info maps each pinned key to its source, either the
variable name or the config file path, for example
`{"heartbeat_interval":"GLOSKI_MASTER_HEARTBEAT_INTERVAL","probes":"/srv/gloski/data/config.json"}`.
The dashboard shows a pinned field read-only and names the source. A `PATCH`
that includes a pinned key is refused as a whole with `400`, `code:
"setting_pinned"`, and an error such as `setting is pinned: heartbeat_interval is set by
GLOSKI_MASTER_HEARTBEAT_INTERVAL; change or remove it there to edit it here`.

## System

All routes are **auth**.

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/system/self-test` | wrapped `SelfTestResult`: `status` (`ok`, `warning`, `critical`), ordered `lines` (`key`, `section`, `title`, `status`, `summary`, optional `detail`, `advice`, `code`, `severity`, `depends_on`, `hidden_by`, `action`), `generated_at`. A failing line's `action` is `{label, kind, device_id?, target?}` — the fix the dashboard renders as a button (`kind` is `navigate`, `device_start`, `device_restart`, `device_trust`, `device_diagnose`, `setting_edit`, `maintenance_run`, `copy_command`, `open_logs` or `probe_run`) |
| `GET` | `/api/health/probes` | wrapped `probes`: one per configured definition (`id`, `kind`, `target`, `interval`, `timeout`, optional `accepted`, `skip_verify`) each with `devices` (latest result per device: `device_id`, `device_name`, `online`, optional `status`, `summary`, `ran_at`, `duration_ms`, `stale`) |
| `POST` | `/api/health/probes/run` | **auth**, body `{check_id, device_ids?}`: runs one configured probe now on those devices (all devices when omitted) through the agent check path and stores the result; returns `results` (`device_id`, optional `status`, `summary`, `error`). `400` for an unknown `check_id` |
| `GET` | `/api/health/access` | wrapped `AccessReport`: the last SSH access check, never runs SSH. `master` (the master's Tailscale lines the device checks depend on), `devices` (`device_id`, `device`, `status`, `checks` as self-test lines, optional `checked_at`), optional `checked_at` |
| `POST` | `/api/health/access` | runs the SSH access check on every deployed device now (4 at a time, 25 s each; a run within 5 s returns the cached result) and returns the `AccessReport` |

`section` is one of `Data & storage`, `Agents & builds`, `Network & SSH` or
`Other`; lines stay
in a stable order and the UI groups them by this field.

The self-test only reads state; its one write is a probe file in the data
directory that is deleted in the same call. Checks that cannot apply yet
(log files) are present with status `skipped` and do not affect the
overall status.

Each line has a stable `code` naming the problem it reports, a `severity`
(`critical`, `warning`, `info`) and, when it fails, a one-line `advice`. A line
with `depends_on` relies on the check with that code; when the parent also
fails, the child gets `hidden_by` set to the highest failing ancestor and does
not count toward the overall status. `Network & SSH` checks Tailscale on the
master (`tailscale`, `tailscale-api`, `tailscale-dns`), that the advertised
agent URL resolves to an address the master listens on (`agent-url-local`)
and that the SSH key file is readable (`ssh-key`).

The access check runs per deployed device, skipping the master's own: tailnet
peer online (`tailnet_peer_offline`), SSH port reachable (`ssh_unreachable`),
login and the auth method used (`ssh_auth_failed`; the summary names the key or
`none (Tailscale SSH)`), root or not (`agent_not_root`, info only), and
whether the install directory `/tmp/gloski` is writable
(`install_dir_not_writable`). Each step depends on the one before.

## Fleet and deployments

All routes are **auth**.

| Method | Path | Body / query | Response |
|---|---|---|---|
| `GET` | `/api/dashboard` | — | wrapped `devices`, `online`, `offline`, `verdict` (counts), `issues` (`id`, `severity`, `title`, `detail`, optional `advice`, `reason`, `action` as on self-test lines, `device_id`, `evidence`, `since`), `check_matrix` (blocks carry optional `reason` and `action`), `recent_jobs`, `generated_at` |
| `GET` | `/api/fleet/ws` | — | WebSocket, see below |
| `GET` | `/api/devices` | — | wrapped `{"devices":[Device]}` |
| `POST` | `/api/devices/deploy` | `name`, `host`, `user`, `ssh_port` | wrapped `Deployment`; `400` when the master has no builds or validation fails |
| `GET` | `/api/devices/{id}` | — | wrapped `Device` |
| `DELETE` | `/api/devices/{id}` | — | wrapped `{"removed":true}`; `400` for the master device while its local agent runs |
| `POST` | `/api/devices/{id}/start` | — | wrapped `{"pid":"...","status":"running"}`; installs over SSH now |
| `POST` | `/api/devices/{id}/stop` | — | wrapped `{"stopped":<bool>,"status":"stopped"}`; `400` when offline and not deployed over SSH |
| `POST` | `/api/devices/{id}/trust-host` | — | forgets the stored SSH host key, then starts; same response as start |
| `POST` | `/api/devices/{id}/diagnose` | — | wrapped `Diagnosis`: `device_id`, `device`, `status`, `headline`, `advice`, `steps` (each optionally with an `action`), `generated_at`; `404` when the device does not exist |
| `GET` | `/api/devices/{id}/conditions` | — | wrapped `device_id`, `conditions`: named observations (`type` `Ready`, `AgentManaged`, `AgentBuildCurrent`, `SSHReachable` or `StatsFresh`; `status` `true`/`false`/`unknown`, `reason`, `message`, optional `last_transition`, `last_probe`, `action`) computed from cached facts; never probes the device. `404` when the device does not exist |
| `GET` | `/api/devices/{id}/events` | — | wrapped `device_id`, `events` (newest first, at most 50): aggregated timeline (`type` `Normal`/`Warning`, `reason`, `message`, `source`, `first_at`, `last_at`, `count`, optional `action`) from device actions, problem jobs, failed deployments, the offline transition and failing checks |
| `GET` | `/api/devices/{id}/actions` | — | wrapped `{"actions":[DeviceAction]}`, newest first, at most 20 |
| `POST` | `/api/devices/{id}/actions/{actionId}/undo` | — | wrapped `{"undone":true}`; `400` when the action is not reversible or was already undone |
| `GET` | `/api/devices/{id}/history` | `metric` (empty = all), `range` (default `1h`, capped at `1h`), `limit` | wrapped `{"samples":[MetricSample],"metric":"...","range":"1h0m0s"}`; `400` for a bad range or limit, `404` for an unknown device |
| `GET` | `/api/deployments` | — | wrapped `{"deployments":[Deployment]}` |
| `GET` | `/api/deployments/{id}` | — | wrapped `Deployment` |
| `GET` | `/api/tailnet/peers` | — | wrapped `available`, `backend_state`, `self`, `peers`; `available:false` plus `error` when tailscaled is unreachable |

### Scripts and services

All routes are **auth**.

| Method | Path | Body / query | Response |
|---|---|---|---|
| `GET` | `/api/scripts` | optional `device_id` | wrapped `{"scripts":[Script]}` |
| `POST` | `/api/scripts` | `name`, `kind` (`task` \| `service`), `command`, `cwd`, `stop_command`, `schedule`, `enabled`, `restart_policy`, `timeout_sec`, `confirm_before_run`, `exclusive`, `params`, `device_ids`, and for services `healthcheck_command`, `healthcheck_interval_sec` (0 = 60s), `healthcheck_failures` (0 = 3) | wrapped `Script`; `400` on validation error |
| `GET` | `/api/scripts/{id}` | — | wrapped `Script`; `404` when missing |
| `PATCH` | `/api/scripts/{id}` | same fields as `POST` | wrapped `Script` (syncs `targets` while keeping existing desired state) |
| `DELETE` | `/api/scripts/{id}` | — | wrapped `null`; cancels any active jobs on connected targets |
| `POST` | `/api/scripts/{id}/run` | optional `device_ids`, `command`, `cwd`, `params` | wrapped `{"results":[RunResult]}` (one per target; offline or exclusive-blocked devices return `offline` / `skipped`) |
| `PATCH` | `/api/scripts/{id}/targets/{deviceId}` | `command_override`, `cwd_override` | wrapped `Target`; sets per-device command/cwd overrides |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/start` | — | wrapped `Target`; works while the device is offline too: persists `desired_state=running` and the reconciler launches the service when the agent reconnects |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/stop` | — | wrapped `Target` |
| `POST` | `/api/scripts/{id}/targets/{deviceId}/restart` | — | wrapped `Target`; works offline likewise (with an active job the target waits in `restarting` until reconnect, then the old job is cancelled and relaunched) |

A `Script` has `id`, `name`, `kind`, `command`, optional `cwd`, `stop_command`
and `schedule`, `enabled`, `restart_policy`, `timeout_sec`,
`confirm_before_run`, `exclusive`, `params`, the service healthcheck fields
`healthcheck_command` (omitted when empty), `healthcheck_interval_sec` and
`healthcheck_failures`, optional `last_scheduled_at`, `created_at`,
`updated_at` and `targets`. A `Target` has `script_id`, `device_id`,
`desired_state`, `status`, optional `current_job_id` and `last_job_id`
(kept after the current job clears, so the last run's log stays linked),
optional `command_override` and `cwd_override`, `consecutive_failures`,
optional `next_restart_at` and `last_run_at`, optional `last_status` and
`last_error`, optional `last_health_at`, `health_failures` and optional
`health_error`.

`verdict` counts matrix blocks as `ok`, `warning`, `critical` and `unknown`.
These are counts, not a score; stale and never-run blocks are `unknown`.

`CheckMatrix` has `groups` (ordered column names) and `rows` (one per device,
critical rows first). Each row has `device_id`, `device_name`, `device_status`
and `cells`, one per group; a cell holds `checks`, one block per known check ID.
A block has `check_id`, `status`, `summary`, `stale`, `ran_at` and optional
`details`, `reason` and `action` (a failing native-probe block offers
`probe_run` — Run now — for that device). Every device also gets built-in blocks for Connectivity, Health,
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

The agent uses the device's own `systemctl --user` (the agent user's units
only; system units are not managed) and Podman CLI. Names are validated on
the agent before any command runs; `start`, `stop` and `restart` use a
20-second deadline. No shell interpolation is involved.

| Method | Path | Body | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/user-services` | — | wrapped `[SystemdUnit]` (`unit`, `load`, `active`, `sub`, `description`), failed and inactive first |
| `POST` | `/api/devices/{id}/api/user-services/{name}/{op}` | — | wrapped `{"unit":...,"op":...}`; `op` is `start`, `stop` or `restart` |
| `GET` | `/api/devices/{id}/api/user-services/{name}/logs` | — | wrapped `{"name":...,"op":"logs","lines":[...]}`: last 500 journal lines (`journalctl --user -u <unit> -o short-iso`), capped at 64 KB; older agents answer `unsupported operation: logs` |
| `GET` | `/api/devices/{id}/api/containers` | — | wrapped `[ContainerInfo]` from `podman ps -a --format json`, stopped first |
| `POST` | `/api/devices/{id}/api/containers/{name}/{op}` | — | wrapped `{"name":...,"op":...,"runtime":...}`; `op` is `start`, `stop` or `restart` |
| `GET` | `/api/devices/{id}/api/containers/{name}/logs` | — | wrapped `{"name":...,"op":"logs","lines":[...]}`: last 500 lines (`podman logs --tail 500`), capped at 64 KB |

An invalid operation returns `400`. A CLI failure returns `502` with the
device's own error text (for example a Podman permission error).

### Jobs

| Method | Path | Body | Response |
|---|---|---|---|
| `GET` | `/api/devices/{id}/api/jobs` | — | raw `{"jobs":[Job]}`; newest 200 |
| `POST` | `/api/devices/{id}/api/jobs` | `command` (required), `cwd`, optional `stop_command` | raw `Job`; `400` when `command` is blank. Use `/api/scripts/{id}/run` for script jobs |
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
| `POST` | `/api/devices/{id}/api/files/copy` | `items` (paths), `destination` (folder), `mode` (`copy` default, or `move`), `conflict` (`""`, `overwrite`, `skip`, `rename`), optional `source_device` | same device: wrapped `{"mode","destination","results":[{"path","target","status","error","code","bytes"}],"copied","skipped","failed","bytes"}`; another `source_device`: `202` wrapped `FileOperation` (see **Copy between devices**) |
| `POST` | `/api/devices/{id}/api/files/upload` | multipart: `path` part, then `file` part | raw `{"filename":"...","size":<bytes>}`; up to 8 GiB |

`FileEntry` has `name`, `path` (tilde form under the home directory), `type`
(`file` or `directory`), `size`, `modified`, `permissions`,
`mode` (the Go `os.FileMode` of the entry itself; symlinks are not followed)
and, for a symlink, `link_target`.

**Copy and move** (`/files/copy`) with no `source_device`, or the route's own
device, work on one device. Items keep their names
in `destination`, which must exist. With `conflict` empty, any name that
already exists makes the whole request fail with `409`, `code: "file_exists"`
and `data: {"conflicts": [names]}`, before anything is copied, so the
dashboard can ask. `overwrite` replaces a file and merges a folder into a
folder (files in the target that are not in the source stay); a file over a
folder or the reverse is an item error. `skip` leaves the target and reports
the item `skipped`. `rename` writes `name (1).ext`, `name (2).ext`, ... (a
leading dot is not an extension: `.bashrc (1)`). Moving an item into the folder
it is already in is `skipped`. A folder into itself or a subfolder is `400`
`copy_into_itself`. The destination of a copy, and both ends of a move, follow
the protected-path rule of delete and rename (`protected_path` per item); a
copy may read from anywhere. Each item is one agent request (timeout 2 hours):
a move is a rename, and across filesystems (`EXDEV`) a copy then a delete of
the source after the copy is complete. A copy keeps mode bits and modification
times, copies symlinks as links, leaves out devices, pipes and sockets inside a
folder (a move that would have to copy them fails instead, keeping the
source), and is written to `<target>.gloski-part` and renamed into place, so an
interrupted copy never leaves a half file under the real name (a stale part is
replaced on the next try). The answer is `200` with one result per item
(`ok`, `skipped` or `error` with the device's message and a code), so a partial
failure is reported item by item; an offline device is `502` as for other file
routes. The master logs a `files.copy` / `files.move` span with `items`,
`copied`, `skipped`, `failed`, `bytes` and the duration. A reverse proxy in
front of the master must allow a long request for a large copy.

**Copy between devices.** With `source_device` set to another device, the
items on that device are copied (or moved) into `destination` on the route's
device. Both devices must be online (`502 agent_offline` names the one that is
not). The conflict rules and the `409 file_exists` answer are the same as on
one device; the into-itself and already-in-this-folder rules do not apply,
since the paths are on different machines. The master answers `202` with a
`FileOperation` and does the work in the background; bytes never pass through
the browser.

| Method | Path | Response |
|---|---|---|
| `GET` | `/api/file-ops` | wrapped `[FileOperation]`, newest first |
| `GET` | `/api/file-ops/{id}` | wrapped `FileOperation`; `404` once it is forgotten |
| `POST` | `/api/file-ops/{id}/cancel` | wrapped `FileOperation`; the state turns `cancelled` once the current file has stopped |

`FileOperation` has `id`, `mode`, `state` (`running`, `done`, `failed`,
`cancelled`), `phase` (`scanning`, `copying`, `finished`), `source_device`,
`source_name`, `target_device`, `target_name`, `items`, `destination`,
`conflict`, `path` (`direct` or `master`: how the bytes travel now),
optional `path_reason` (why the master is used), optional `current` (source
path being copied), `files_done`, `files_total`, `bytes_done`, `bytes_total`,
`errors` (`[{path, error, code}]`, at most 200), `skipped`
(`[{path, reason}]`: special files and conflict skips), `results` (one
`copyItemResult` per item, filled at the end), optional `error` and `code`
(why the operation failed or was cancelled), `trace_id`, `started_at`,
optional `finished_at`. A failed file does not stop the operation: it is
listed in `errors` and the next one goes on; cancel is the way to abort.
The state is `failed` when any item had an error. Operations live in memory
only: the newest 50 finished ones are kept for at most an hour, running ones
always; a master restart forgets them (a part file left on the target is
replaced on the next attempt; copies are not resumed).

The master lists the source folders and sends file by file. A new folder is
built as `<folder>.gloski-part` on the target and renamed into place at the
end (a cancel removes it); an `overwrite` merges into the existing folder.
Each file is written to `<file>.gloski-part` and renamed when complete, with
its mode bits and modification time; folders get theirs after their
contents; symlinks are recreated as links; devices, pipes and sockets are
left out and listed in `skipped`. A move deletes a source item only when all
of it arrived with nothing skipped. Each file goes **direct** when the
`direct_transfers` setting is on (the default): the source device serves it
on a short-lived port, the target pulls it. If the target cannot connect to
any address, the file and the rest of the operation go through the
**master** (`path: "master"`, `path_reason` says why). The master logs one
span per operation, `files.copy_between_devices` or
`files.move_between_devices`, with both devices, `path`, `path_reason`,
`files`, `bytes`, `errors` and the code of a failure.

Contents move over HTTP on the agent port, not the gRPC stream. An upload
replaces its target only when the whole body arrived, so a failed transfer
leaves the old file in place. Only images, audio, video and PDF are served
inline; SVG and HTML are downloads on purpose.

### Terminal

`GET /api/devices/{id}/api/terminal?cwd=...&cols=80&rows=24&session=<id>&title=<name>` upgrades
to a WebSocket. Supplying `session` reattaches to a live PTY; the browser keeps
the id stable across refreshes and reconnects. `title` names the session and is
shared across viewers; a non-empty `title` on reattach updates it.

- Client to master: text frames are keystrokes. A 5-byte binary frame is a
  resize: `[0x01, cols_hi, cols_lo, rows_hi, rows_lo]`.
- Master to client: binary frames are PTY output. On reattach the agent first
  replays up to 128 KB of recent output for the new viewer.
- Every browser attached to the same session sees shared output and any viewer
  may type. Closing one browser's socket removes only that viewer; the shared
  PTY keeps running. The socket closes for that viewer when the shell exits.
- `GET /api/devices/{id}/api/terminals` lists live sessions with `id`, `title`,
  `cwd` and `started_at`. `POST /api/devices/{id}/api/terminals/{sessionId}/close`
  ends one explicitly.
- The socket fails with `502` before the upgrade when the agent is offline.

## WebSockets

All WebSocket handshakes go through the same origin check as writes.

**Fleet** (`/api/fleet/ws`) is the global dashboard WebSocket. It accepts text
JSON subscription frames (`{"action":"subscribe"|"unsubscribe","topics":["fleet:stats","stats:<deviceId>","jobs:<deviceId>","job_logs:<jobId>","scripts","file_ops"]}`)
and sends text JSON events:

1. `{"type":"snapshot","devices":[Device]}` immediately on connect.
2. `{"type":"devices","devices":[Device]}` only when fleet membership, status or deployment changes (never on routine heartbeats).
3. `{"type":"notification", ...}` globally.
4. `{"type":"script.updated"|"script.deleted", ...}` only to `scripts` subscribers.
5. `{"type":"device.stats","device_id":"...","stats":Stats}` only to `stats:<deviceId>` or `fleet:stats` subscribers (immediately on subscribe, then every 2 seconds for per-device subscribers and every 5 seconds for fleet-wide ones while subscribed; reverts to default 10-second idle heartbeats when unsubscribed).
6. `{"type":"job.updated"|"job.deleted", ...}` only to `jobs:<deviceId>` subscribers.
7. `{"type":"job.log","job_id":"...","delta":{"start_offset":...,"end_offset":...,"data":...}}` only to `job_logs:<jobId>` subscribers.
8. `{"type":"file_op.updated","operation":FileOperation}` only to `file_ops` subscribers: one per known operation on subscribe, then at most two a second per running operation, and at once on every state change.

A slow client is dropped rather than stalling heartbeats. The server pings
every 25 seconds and expects a pong within 60 seconds.

**Stats** (`.../stats/ws`) remains available as a fallback endpoint sending cached
`Stats` every 2 seconds.

## Agent transport port

The agent TCP port (`9090` by default, bound on every local unicast address)
carries two protocols on one listener: gRPC h2c for agents, and plain HTTP for
`GET /healthz` → `ok` and `GET`/`POST /agent/transfer/{id}`, where an agent
fetches or sends the contents of one file transfer by its one-time id. The master's own
agent uses the Unix socket `<data_dir>/agent.sock` instead. This port is not
part of the browser API.

For a direct copy between devices the source agent opens its own short-lived
listener on an ephemeral TCP port on all its addresses and serves
`GET /peer/transfer/{id}` once (with `Content-Length`) to the target agent.
It closes after that transfer, after 60 s without a request or progress, or
when the master stops it on cancel.
