# Browser API Client

The dashboard talks to the master through a typed TypeScript client in
`web/src/shared/api`, plus master-level helpers in `web/src/shared/tower`.
There is no standalone npm package; it is built and consumed inside the web
app.

## Design

- **One transport.** `HttpClient` (`shared/api/http.ts`) sends every request.
  Device-scoped clients use it directly; the master-level helpers in
  `shared/tower/client.ts` call it through one shared instance. Both get the
  same timeout handling, request ids, console trace and error type.
- **One error type.** Failures are `GloskiError` with the HTTP `status` (0 for
  network errors) and the master's own reason as the message. A `200` answer
  with `success: false`, and a `200` that is not JSON (a proxy login page, for
  example), are errors too.
- **Two calling styles on top.** Device resources (`files`, `jobs`, `system`,
  `terminal`) return a result (`{ data, error }`) that callers `unwrap()`.
  Master helpers (`listDevices`, `runScript`, …) return the data and throw.
- **Per-device scoping.** Each device gets a client whose API prefix is
  `/api/devices/{id}/api`; the master forwards those calls to the agent.
- **Request correlation.** Every call sends `X-Request-ID` and writes
  `[gloski] -> id METHOD path` and `[gloski] <- id … status ms` lines to the
  browser console, with credentials redacted. The master prints the same id in
  its `api` log line. File contents (`/files/read`, `/files/write`) and
  uploads are never printed.
- **Timeouts.** Calls time out after 30 seconds. Slow master actions (deploy,
  start, stop, trust host, diagnose, undo, remove device, maintenance, systemd
  and container actions) allow 10 minutes.
  Uploads have no time limit; a large file over a slow link can take hours.

## What the client covers

Every method is backed by a route on the master; clients for routes that no
longer exist were removed.

| Area | Capabilities |
|---|---|
| Master & fleet (`shared/tower`) | Info, dashboard summary, fleet WebSocket, tailnet peers, deploy/start/stop/trust-host, diagnose, action history & undo, device metric history, self-test, scripts and their per-device targets, systemd units, containers |
| System | Current stats, live 2-second stats WebSocket, running processes |
| Files | Directory listing, bounded text read, write, mkdir, rename, delete, streaming upload, Range-capable download |
| Jobs | List, start, inspect, fetch logs, stop, delete |
| Terminal | Interactive WebSocket PTY with auto-reconnect and resize frames |

## Verification

```bash
cd web
bun run type-check
bun test src/shared/api src/shared/tower
```
