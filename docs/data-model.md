# Data model

All durable fleet state is in the master's SQLite database. Agents keep no
durable fleet state: credentials, running jobs, terminals and buffered output
live only in memory. Detached managed services are the one on-device exception:
they keep metadata and their own output log in a temporary directory so they can
be adopted after an agent restart.

## Where the data lives

| Path | Contents |
|---|---|
| `<data_dir>/master.db` | The master SQLite database |
| `<data_dir>/master-join-token` | Enrollment token, generated on first start, mode `0600` |
| `<data_dir>/known_hosts` | SSH host keys trusted by the master |
| `<data_dir>/agent.sock` | Unix socket for the master's own agent |
| `<data_dir>/gloski-agent` | Local agent binary written from the embedded build |
| `<data_dir>/backups/<timestamp>/` | Nightly SQLite (`VACUUM INTO`) and join-token snapshots (newest 7 kept) |
| `<data_dir>/logs.db` | Log lines from the master and every agent, in their own SQLite file (7 days, at most 500,000 lines; not backed up) |

The database opens with WAL, `busy_timeout=5000`, foreign keys on,
`synchronous=NORMAL`, and immediate transactions. Pragmas must be written as
`_pragma=name(value)` in the DSN; older parameter forms are silently ignored.

## Migrations

`schema_migrations(version, applied_at)` records the applied versions;
`LatestVersion()` is the highest the master knows. Migration 1 is a baseline
that creates every table and index in its current form. Later schema changes
append version 2, 3, … to `server/internal/database/migrations.go`; never edit
the baseline.

## Tables in use

### `devices`

One row per enrolled device, keyed by name for identity. Re-registering a name
rotates its token and keeps its ID.

| Column | Meaning |
|---|---|
| `id` | UUID, primary key |
| `name` | Display name, unique; the current identity key |
| `url` | Display label (`grpc://agent`) |
| `token` | Device token, unique; rotated on every register |
| `hostname`, `platform`, `version` | Reported by the agent |
| `stats_json` | Last saved device stats snapshot marshalled as JSON |
| `created_at`, `last_seen`, `updated_at` | Timestamps; see below for when `last_seen` is written |
| `deploy_id` | Link to `deployments.id`, empty for unmanaged devices |
| `master` | `1` for the master's own device |
| `machine_id` | Agent-reported machine identity; stored but not returned by the API |
| `on_disconnect`, `disconnect_grace_sec` | Agent disconnect policy (`keep_running` or `stop_after_grace`) and grace seconds |
| `offline_since`, `offline_reason` | When and why the device went offline; cleared on reconnect |

Heartbeats do not write this row. The registry keeps each device's latest
stats and last-seen time in memory and saves them to `stats_json` and
`last_seen` once a minute and when the device goes offline, so the row is at
most a minute behind what the API returns.

`status` is not a column. It is computed: online while the agent stream is
connected, otherwise offline. Systems without a live connection check fall back
to `last_seen`.

### `deployments`

One row per SSH installation. Tokens are never stored here.

| Column | Meaning |
|---|---|
| `id` | UUID |
| `name`, `host`, `ssh_user`, `ssh_port`, `agent_port`, `master_url` | Install target |
| `status` | See below |
| `remote_pid` | PID reported by the install script |
| `device_id` | Set when the device enrolls |
| `error` | Last failure, in plain words |
| `connect_diag` | JSON bundle collected from the device when an install succeeded but the agent never connected (configured master URL, process state, dial error, log tail). Empty when there is nothing to show. |
| `created_at`, `updated_at` | Timestamps |

Statuses: `pending` (record created), `running` (install succeeded),
`stopped` (owner stopped it; the lifecycle loop leaves it alone), `failed`
(install or stop failed).

### `check_results`

One row per run of a check or native probe. A check that does not apply to a
device records `skipped`, and a check that has never run has no row at all.
Neither looks like a failure.

| Column | Meaning |
|---|---|
| `id` | Autoincrement; breaks ties within the same `ran_at` |
| `check_id`, `device_id` | The pair this result belongs to |
| `status` | `ok`, `warning`, `critical`, `skipped` or `unknown` |
| `summary` | One factual summary line |
| `details_json` | Ordered key/value details |
| `ran_at` | When the check ran |
| `duration_ms` | How long it took |
| `interval_ns` | The check's schedule at run time; staleness is `now - ran_at > 2 × interval` |

Native probes (`GLOSKI_PROBES`) write into this table: one aggregated result per
(device, check, interval), computed from a bounded in-memory window of recent
runs. An index on `(check_id, device_id, ran_at DESC, id DESC)` keeps latest
result and short history reads fast. A daily maintenance pass prunes check
history to the newest 20 rows per `(check_id, device_id)` pair.

### `metric_samples`

One row per metric value recorded from a device heartbeat. The master writes at
most one sample per (device, metric) every ten seconds, keeping a rolling
1-hour window.

| Column | Meaning |
|---|---|
| `device_id`, `metric` | The series this value belongs to |
| `ts` | When the master sampled it (UTC) |
| `day` | `ts` formatted as `YYYY-MM-DD` |
| `value` | Metric value (% for CPU, memory, swap, disks; load1; bytes/sec for network rates) |

Metric names are `cpu`, `memory`, `swap`, `load1`, `network_rx`, `network_tx`,
and `disk:<mount_point>`. Samples older than one hour are pruned on write and
during the daily maintenance pass.

### `device_actions`

One master-owned change to a device (currently agent start, stop, restart,
trust-host, and undo).

| Column | Meaning |
|---|---|
| `id` | UUID |
| `device_id` | Owning device |
| `kind` | `agent_start`, `agent_stop`, `agent_restart`, `trust_host`, `undo` |
| `target` | What was changed (`agent`) |
| `from_value`, `to_value` | Wanted deployment state before and after |
| `result`, `error` | `ok` or `failed`, and why it failed |
| `undoable` | `1` when the previous wanted state is known |
| `undone_at` | Set when undo succeeded; an action cannot be undone twice |
| `created_at` | When the change was made |

The device page displays the newest 20 entries.

### `agent_jobs`

A command the master owns.

| Column | Meaning |
|---|---|
| `id` | UUID and gRPC request ID |
| `device_id` | Owning device |
| `script_id`, `run_kind` | Optional link to `scripts.id` and run origin (`adhoc`, `task`, `schedule`, `service`) |
| `command`, `cwd` | What to run |
| `status` | See below |
| `pid`, `detached` | Remote OS PID and whether the run is detached from `gloski-agent` |
| `exit_code` | Agent-reported; `0` until a result arrives |
| `error` | Failure text, if any |
| `created_at`, `started_at`, `finished_at` | Timestamps |
| `last_seq` | Newest output sequence stored; used to drop replays and mark gaps |
| `log_bytes` | Bytes of log stored so far; capped at 10 MB per job |
| `log_truncated` | `1` once the truncation notice has been written |

### `scripts` and `script_targets`

Master-owned shell scripts (one-off tasks, scheduled jobs, and managed services)
and their per-device target state:

- `scripts`: `id`, `name`, `kind` (`task` | `service`), `command`, `cwd`,
  `stop_command`, `schedule` (duration or 5-field cron), `enabled`,
  `restart_policy` (`never` | `on-failure` | `always`), `kill_on_agent_exit`,
  `on_disconnect` (`inherit` | `keep_running` | `stop_after_grace`),
  `timeout_sec`, `confirm_before_run`, `exclusive`, `params_json`,
  `last_scheduled_at`, `created_at`, `updated_at`.
  - `timeout_sec` kills a run after the given number of seconds; `exclusive`
    skips a task run while another task is active on the device; `params_json`
    defines named, validated runtime inputs exposed to the shell without
    interpolation. `confirm_before_run` is stored and shown in the UI but is
    not enforced by the master. Service scripts do not use these guards.
- `script_targets`: `(script_id, device_id)`, `desired_state` (`running` |
  `stopped`), `status` (`idle` | `running` | `restarting` | `stopped` |
  `backoff` | `crash_loop` | `skipped`), `current_job_id`,
  `command_override`, `cwd_override`,
  `consecutive_failures`, `next_restart_at`, `last_run_at`, `last_status`,
  `last_error`.

### `agent_job_logs`

One row per streamed output chunk.

| Column | Meaning |
|---|---|
| `id` | Autoincrement, orders chunks |
| `job_id` | Owning job |
| `chunk` | Raw bytes, stdout or stderr |
| `stderr` | `1` for stderr and for synthetic gap/truncation notices |
| `start_offset`, `end_offset` | Contiguous byte range `[start_offset, end_offset)` for delta streaming and tail/before/after pagination |
| `created_at` | Timestamp |

### `tower_settings`

Key/value overrides (`log_level`, `device_timeout`, `deploy_timeout`) saved via
`PATCH /api/tower/settings` and re-applied when the master starts.

| Column | Meaning |
|---|---|
| `key` | Setting key |
| `value` | String value |
| `updated_at` | Last update timestamp |

## Status lifecycles

**Job**

```
pending ──▶ running ──▶ finished
   │           ├──────▶ failed
   │           └──────▶ stopped
   └──────────────────▶ failed       (command could not be sent)
pending/running ──────▶ abandoned    (agent no longer holds it after reconnect)
```

Terminal states are final so late results cannot overwrite them. Deleting a
device deletes its jobs and logs. Each job keeps at most 10 MB of log; the
chunk that crosses the limit is replaced by a truncation notice. A daily
maintenance pass deletes terminal jobs (and their logs) finished more than 30
days ago.

**Deployment**

```
pending ──▶ running ──▶ stopped ──▶ running
   │           │
   └───────────┴──────▶ failed
```

The master's lifecycle loop only re-installs `running` deployments that are
disconnected or outdated. A `stopped` deployment is left alone until someone
presses start.
