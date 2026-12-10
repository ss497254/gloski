# Glossary

Gloski has one word per concept. Use these terms in code, commits, docs and UI
copy.

| Term | Meaning |
|---|---|
| **Gloski** | The project and the product. |
| **master** | The control process: dashboard, browser API, SQLite database, and agent lifecycle. |
| **agent** | The device-side process (`gloski-agent`). One per device, including the master host. |
| **device** | A machine enrolled in the fleet. |
| **master device** | The device record representing the master host itself; its agent connects over a Unix socket. |
| **local agent** | The agent on the master host, started and supervised as a child process by the master. |
| **remote agent** | An agent on another device, reached over h2c on the agent port (LAN, bridge or Tailscale). |
| **deployment** | The SSH record of how an agent was installed on a device. |
| **install phase** | The named stage in an install error (`platform`, `prepare`, `binary`, `config`, `replace`, or `start`), carried in the error text. |
| **job** | A command the master owns and one agent executes. |
| **script** | A saved shell command on the master that runs on target devices as an on-demand task, scheduled job, or managed service. |
| **script parameter** | A named runtime input on a script, validated on the master and passed to the shell as `GLOSKI_PARAM_<NAME>` without shell interpolation. |
| **exclusive task** | A task script marked `exclusive` that cannot start while another non-service task runs on the same device, and blocks other tasks until it finishes. |
| **managed service** | A long-running script whose desired state (`running` or `stopped`) and restart policy are reconciled by the master. Starting or restarting one while its device is offline records the desired state and acts on reconnect. |
| **service healthcheck** | An optional separate script on a managed service, run on the device while the service runs: exit 0 means healthy, and after the configured number of consecutive failures the master restarts the service unless its restart policy is `never`. |
| **master grace period** | How long an agent may go without reaching the master (Settings, default 5 minutes). Past it the agent stops every job, service and terminal it started and exits; the master reinstalls it and the reconciler restarts its services. |
| **crash loop** | Service state entered after several consecutive rapid failures, pausing automatic restarts until manually started. |
| **session** | One live bidirectional gRPC stream for a device. |
| **trace ID** | The ID of one dashboard request (`X-Request-ID`), written on every master and agent log line that request causes. |
| **log store** | `<data_dir>/logs.db` on the master: every log line from the master and from agents, read through `GET /api/logs`. |
| **diagnosis** | An ordered chain of connection checks from the master outwards, with the first broken link as the headline. |
| **self-test** | A read-only checklist of the master's own health, shown on the Health page. |
| **health check code** | The stable snake_case code a self-test or access line reports when it fails, such as `tailscale_down`. A line's `depends_on` names its parent's code; when the parent fails too, the child is hidden behind it (`hidden_by`) and does not count. |
| **health action** | The one working fix a failing health row offers as a button, beside its reason and since-when — for example Start agent, Diagnose, Trust new key, open a setting, run maintenance, copy a command, open logs, or re-run a probe. A row that cannot be fixed from the dashboard says so (copy the command or open logs) instead of pretending. |
| **condition** | A named observation about a device shown on its overview (for example Ready, AgentManaged, AgentBuildCurrent, SSHReachable, StatsFresh): a status (`true`, `false` or `unknown`), a reason code, a plain message, when it last changed and when it was last probed. Computed from cached facts only; reading it never probes the device. |
| **device event** | One aggregated entry on a device's events timeline (Normal or Warning): what happened, why, its source (device actions, jobs, deployments, fleet, checks), first and last seen, and how often. Derived at read time; there is no event table. |
| **access check** | The on-demand SSH check of every deployed device on the Health page: reachable, login and auth method, root or not, install directory writable. The last result is kept with its time. |
| **error code** | A stable snake_case `code` naming a known failure cause, in the API error body, on the `api` log line and span, and filterable on the Logs page. Listed in the [HTTP API reference](http-api.md#error-codes). |
| **live setting** | A master setting edited on the Settings page, stored by the master and applied at once. |
| **pinned setting** | A live setting that the config file or a `GLOSKI_` environment variable sets. It wins at every start, shows read-only in Settings with its source, and the API refuses to change it. |
| **topic subscription** | A client-selected filter on `/api/fleet/ws` (`fleet:stats`, `stats:<deviceId>`, `jobs:<deviceId>`, `job_logs:<jobId>`, `scripts`, `file_ops`) that scopes live WebSocket updates to active views. |
| **log delta** | A contiguous byte-addressed job output slice (`[start_offset, end_offset)`) pushed over `/api/fleet/ws` (`job.log`) and paired with tail-first HTTP pagination. |
| **device action** | A master-owned change to a device, recorded so it can be explained and, when the previous wanted state is known, undone. |
| **undo** | Restoring the wanted state recorded in a reversible device action. |
| **check result** | One run of one check or native probe on one device: verdict, summary, details, timing. |
| **native probe** | A TCP, HTTP, DNS or TLS check run by the agent itself, requested over the existing gRPC stream. |
| **host tool** | A read-only list or a start/stop/restart action run by the agent through the device's own `systemctl --user` (the agent user's units; system units are not managed) or rootless Podman CLI, with names validated before execution and no shell involved. |
| **stable check ID** | A deterministic hash of a probe's kind and target (plus accepted statuses), so schedule changes do not split history. |
| **idle suppression** | Native probes pause after a few minutes with no dashboard or device-stats request; heartbeats and metric sampling continue. |
| **metric sample** | One metric value recorded by the master from a heartbeat at a fixed minimum interval, kept for a bounded recent window. |
| **check group** | A fixed column of the fleet matrix (`Connectivity`, `Health`, `Agent`, `Jobs`, `Storage`, `Services`, `Updates`, `Backups`, plus `Other`), derived from check ID prefixes. |
| **fleet check matrix** | Devices as rows and check groups as columns, one coloured block per check, ordered red first. Grey means skipped, stale or never run. |
| **stale** | A check result older than twice its schedule interval. Recomputed when read. |
| **skipped** | A check that does not apply to a device. Not a failure. |
| **unknown** | A check that has not run, or ran without a usable result. Not a failure. |
| **dashboard** | The React single-page app. |
| **file transfer** | A download or upload of file contents over HTTP on the agent port. |
| **transfer id** | A one-time ID that lets one agent HTTP request reach its transfer. |
| **file operation** | A copy or move between two devices, run in the background on the master with an id, a state (`running`, `done`, `failed`, `cancelled`), progress, the current file and per-file errors. Kept in memory only with a bounded recent history; a master restart forgets them. |
| **direct path** | How a file operation moves a file when the devices can reach each other: the source agent serves it on a short-lived listener and the target agent pulls it. |
| **master path** | The fallback when the target cannot reach the source (or direct transfers are off in Settings): the master joins a download from the source to an upload to the target. |
| **peer listener** | The source agent's one-file TCP listener for the direct path, on an ephemeral port, protected by a one-time id, closed after the file, after a short idle period, or on cancel. |
| **part file** | `<target>.gloski-part`: where a copy is written until it is complete, then renamed to the real name. A part left by an interrupted copy is replaced on the next try, not resumed. |
| **clipboard** | The Files page's Copy/Cut memory: the items, copy or cut, and the device they are on. A copy stays after pasting; a cut is used up. Not the system clipboard. |
| **conflict** | A copy or move target that already exists. The dashboard asks Overwrite (replace a file, merge a folder), Skip or Keep both (`name (1).ext`); one choice applies to the whole paste. |
| **terminal** | A PTY session opened from the browser. |

## Words to avoid

- **server**: only for an actual HTTP or gRPC server. Do not use it for the master.
- **tower / control tower**: product prose only, not a separate code concept from master.
- **worker**: replaced by agent; do not use it in code, prose, or UI.
- **node / host**: use device for a fleet member. Host is fine for the SSH address field inside a deployment.
- **standalone**: removed. There is no standalone mode.
- **upload session / chunked upload**: legacy code removed; real uploads use HTTP file transfers.
