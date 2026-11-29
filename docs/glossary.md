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
| **remote agent** | An agent on another device, reached over h2c on the Tailnet. |
| **deployment** | The SSH record of how an agent was installed on a device. |
| **install phase** | The named stage in an install error (`platform`, `prepare`, `binary`, `config`, `replace`, or `start`), carried in the error text. |
| **job** | A command the master owns and one agent executes. |
| **script** | A saved shell command on the master that runs on target devices as an on-demand task, scheduled job, or managed service. |
| **script parameter** | A named runtime input on a script, validated on the master and passed to the shell as `GLOSKI_PARAM_<NAME>` without shell interpolation. |
| **exclusive task** | A task script marked `exclusive` that cannot start while another non-service task runs on the same device, and blocks other tasks until it finishes. |
| **managed service** | A long-running script whose desired state (`running` or `stopped`) and restart policy are reconciled by the master. |
| **detached service** | A managed service launched in its own session (`setsid`) with file-backed output so it keeps running across `gloski-agent` restarts and upgrades. |
| **disconnect policy** | Per-device setting (`keep_running` or `stop_after_grace`, overridable per service) controlling whether services stop when the agent loses its master stream. |
| **crash loop** | Service state entered after five consecutive rapid failures (< 60s uptime), pausing restarts until manually started. |
| **session** | One live bidirectional gRPC stream for a device. |
| **trace ID** | The ID of one dashboard request (`X-Request-ID`), written on every master and agent log line that request causes. |
| **log store** | `<data_dir>/logs.db` on the master: every log line from the master and from agents, read through `GET /api/logs`. |
| **diagnosis** | An ordered chain of connection checks from the master outwards, with the first broken link as the headline. |
| **self-test** | A read-only checklist of the master's own health, shown on the Health page. |
| **topic subscription** | A client-selected filter on `/api/fleet/ws` (`fleet:stats`, `stats:<deviceId>`, `jobs:<deviceId>`, `job_logs:<jobId>`, `scripts`) that scopes live WebSocket updates to active views. |
| **log delta** | A contiguous byte-addressed job output slice (`[start_offset, end_offset)`) pushed over `/api/fleet/ws` (`job.log`) and paired with tail-first HTTP pagination. |
| **device action** | A master-owned change to a device, recorded so it can be explained and, when the previous wanted state is known, undone. |
| **undo** | Restoring the wanted state recorded in a reversible device action. |
| **check result** | One run of one check or native probe on one device: verdict, summary, details, timing. |
| **native probe** | A TCP, HTTP, DNS or TLS check run by the agent itself, requested over the existing gRPC stream. |
| **host tool** | A read-only list or a start/stop/restart action run by the agent through the device's own `systemctl` or rootless `podman` CLI, with names validated before execution and no shell involved. |
| **stable check ID** | A deterministic hash of a probe's kind and target (plus accepted statuses), so schedule changes do not split history. |
| **idle suppression** | Native probes pause after three minutes with no dashboard or device-stats request; heartbeats and metric sampling continue. |
| **metric sample** | One metric value recorded by the master from a heartbeat, at most once every ten seconds per device and metric (1-hour retention). |
| **check group** | A fixed column of the fleet matrix (`Connectivity`, `Storage`, `Services`, `Updates`, `Backups`, plus `Other`), derived from check ID prefixes. |
| **fleet check matrix** | Devices as rows and check groups as columns, one coloured block per check, ordered red first. Grey means skipped, stale or never run. |
| **stale** | A check result older than twice its schedule interval. Recomputed when read. |
| **skipped** | A check that does not apply to a device. Not a failure. |
| **unknown** | A check that has not run, or ran without a usable result. Not a failure. |
| **dashboard** | The React single-page app. |
| **file transfer** | A download or upload of file contents over HTTP on the agent port. |
| **transfer id** | A one-time ID that lets one agent HTTP request reach its transfer. |
| **terminal** | A PTY session opened from the browser. |

## Words to avoid

- **server**: only for an actual HTTP or gRPC server. Do not use it for the master.
- **tower / control tower**: product prose only, not a separate code concept from master.
- **worker**: replaced by agent; do not use it in code, prose, or UI.
- **node / host**: use device for a fleet member. Host is fine for the SSH address field inside a deployment.
- **standalone**: removed. There is no standalone mode.
- **upload session / chunked upload**: legacy code removed; real uploads use HTTP file transfers.
