# Data model

All durable fleet state is in the master's SQLite database. Agents keep no
fleet database: a remote device holds only the small install config the master
wrote (master URL, join token, name), while running jobs, terminals and
buffered output live only in memory. Every process an agent starts ends with it.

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

`schema_migrations(version, applied_at)` records the applied versions, and the
master treats the highest one as current. Migration 1 is a baseline
that creates every table and index in its current form. Later schema changes
append the next numbered migration; never edit the baseline.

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
| `created_at`, `last_seen`, `updated_at` | Timestamps; see below for when `last_seen` is written |
| `deploy_id` | Link to `deployments.id`, empty for unmanaged devices |
| `master` | `1` for the master's own device |
| `machine_id` | Agent-reported machine identity; stored but not returned by the API |
| `offline_since`, `offline_reason` | When and why the device went offline; cleared on reconnect |

Heartbeats do not write this row, and device stats are never stored. The
registry keeps each device's latest stats and last-seen time in memory and
writes `last_seen` when the device goes offline and when the master stops.
After a master restart a device shows no stats until its agent reports again.

`status` is not a column. It is computed: online while the agent stream is
connected, otherwise offline. Systems without a live connection check fall back
to `last_seen`.

### `deployments`

One row per SSH installation. Tokens are never stored here.

| Column | Meaning |
|---|---|
| `id` | UUID |
| `name`, `host`, `ssh_user`, `ssh_port`, `master_url` | Install target |
| `agent_port` | Unused; kept so older databases need no migration. New rows write `0`. |
| `status` | See below |
| `remote_pid` | PID reported by the install script |
| `device_id` | Set when the device enrolls |
| `error` | Last failure, in plain words |
| `connect_diag` | JSON bundle collected from the device when an install succeeded but the agent never connected (configured master URL, process state, dial error, log tail). Empty when there is nothing to show. |
| `created_at`, `updated_at` | Timestamps |

Statuses: `pending` (record created), `running` (install succeeded),
`stopped` (owner stopped it; the lifecycle loop leaves it alone), `failed`
(install or stop failed).

### Kept in memory, not in the database

These change every few seconds and are cheap to rebuild, so the master keeps
them in memory only. They start empty after a master restart.

- **Check results**: the newest 20 runs per `(check_id, device_id)` pair, each
  with `status` (`ok`, `warning`, `critical`, `skipped`, `unknown`), one
  summary line, ordered details, `ran_at`, duration and the check's interval.
  Staleness is `now - ran_at > 2 × interval`. A check that does not apply
  records `skipped`; one that never ran has no entry. Native probes
  (`GLOSKI_PROBES`) store one aggregated result per (device, check, interval).
- **Metric samples**: at most one value per (device, metric) every ten
  seconds, for the last hour. Metric names are `cpu`, `memory`, `swap`,
  `load1`, `network_rx`, `network_tx` and `disk:<mount_point>`; values are %
  for CPU, memory, swap and disks, load1, and bytes/sec for network rates.
- **Live device stats**: the latest heartbeat per device.

Removing a device drops its entries from all three. Migration 3 dropped the
`check_results`, `metric_samples` and `agent_job_logs` tables and
`devices.stats_json`, then ran `VACUUM` so the file shrinks. Migration 4 dropped
`devices.on_disconnect`, `devices.disconnect_grace_sec`,
`scripts.kill_on_agent_exit`, `scripts.on_disconnect` and `agent_jobs.detached`
when agents stopped outliving the master. Migration 5 added the service
healthcheck columns below, migration 6 added query indexes for the jobs,
deployments and scripts listings the background loops read, and migration 7
added `script_targets.last_job_id`.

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
| `pid` | Remote OS PID |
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
  `restart_policy` (`never` | `on-failure` | `always`),
  `timeout_sec`, `confirm_before_run`, `exclusive`, `params_json`,
  `healthcheck_command`, `healthcheck_interval_sec`, `healthcheck_failures`,
  `last_scheduled_at`, `created_at`, `updated_at`.
  - `timeout_sec` kills a run after the given number of seconds; `exclusive`
    skips a task run while another task is active on the device; `params_json`
    defines named, validated runtime inputs exposed to the shell without
    interpolation. `confirm_before_run` is stored and shown in the UI but is
    not enforced by the master. Service scripts do not use these guards.
  - `healthcheck_*` (services only, migration 5): a separate shell script the
    master runs on the device while the service runs (shell probe, exit 0 =
    healthy), every `healthcheck_interval_sec` seconds (0 = 60s default);
    after `healthcheck_failures` consecutive failures (0 = 3) the service is
    restarted unless its restart policy is `never`.
- `script_targets`: `(script_id, device_id)`, `desired_state` (`running` |
  `stopped`), `status` (`idle` | `running` | `restarting` | `stopped` |
  `backoff` | `crash_loop` | `skipped`), `current_job_id`,
  `command_override`, `cwd_override`,
  `consecutive_failures`, `next_restart_at`, `last_run_at`, `last_status`,
  `last_error`, `last_health_at`, `health_failures`, `health_error`,
  `last_job_id` (migration 7: the most recent run's job, kept after
  `current_job_id` is cleared so the last run's log stays linked).

### Job output files

Job output is not in the database. Each job has one file,
`<data_dir>/job-logs/<job_id>.log`, holding its raw stdout and stderr in
arrival order, plus the gap and truncation notices the master inserts. A byte
offset in the file is the offset the log API and `job.log` deltas use;
`agent_jobs.log_bytes` is the authoritative length, and each chunk is written
at that offset, so bytes left by an interrupted write are overwritten. The file
is removed when the job is deleted or pruned or its device is removed. These
files are not part of the nightly backup. The `agent_job_logs` table from
earlier versions is no longer read or written.

### `tower_settings`

Key/value overrides (`log_level`, `observability_level`, `device_timeout`,
`deploy_timeout`, `agent_grpc_url`, `agent_grace`, `heartbeat_interval`,
`ssh_key_file`, `direct_transfers`, and `allowed_origins` and `probes` as
JSON) saved via
`PATCH /api/tower/settings` and re-applied when the master starts. A key
pinned by the config file or environment is neither loaded nor written.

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

An abandoned job's error says why: `agent exited: away from the master for
more than <grace>` when the device was away longer than the grace period (the
agent stopped its jobs and exited, or the device was off), otherwise `agent
restarted`. A service whose job was abandoned is started again by the
reconciler whatever its restart policy.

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
