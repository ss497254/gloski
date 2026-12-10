# Browser API Client

The dashboard talks to the master through one typed client. There is no
separate npm package; the client lives inside the web app and is shared by all
pages. Exact source paths and implementation choices are in
[implementation-notes.md](implementation-notes.md).

## Design

- **One transport.** Every call goes through the same HTTP layer, which handles
  timeouts, request IDs, console tracing and errors consistently.
- **One error shape.** Failures carry the HTTP status and the master's plain
  reason. A successful-looking response that says it failed, or a non-JSON
  reply such as a proxy login page, is treated as an error too.
- **Two calling styles.** Device-scoped resources return a `{ data, error }`
  result that callers unwrap; master-level helpers return data and throw, and
  pages handle those errors at the call site.
- **Per-device scoping.** Each enrolled device gets a client whose API prefix
  targets that device, so the browser never holds a device credential and the
  master forwards the call to the right agent.
- **Request correlation.** Every call sends a trace ID and writes a short line
  to the browser console; the master logs the same ID. Credentials, file
  contents and uploads are never printed.
- **Timeouts.** Ordinary calls time out promptly; a small set of slow master
  actions allows longer, and uploads have no time limit so a large file over a
  slow link can finish.
- **No dead methods.** Every client method is backed by a master route; stubs
  for removed routes were deleted rather than left to fail at runtime.

## What the client covers

| Area | Capabilities |
|---|---|
| Master & fleet | Info, dashboard summary, fleet WebSocket, tailnet peers, deploy and lifecycle, diagnose, action history and undo, device conditions and events, metric history, top processes, configured probes (list and run-now) and SSH access, self-test, live settings and maintenance, scripts and targets, host tools including their logs |
| System | Current stats (live updates and history ride the fleet WebSocket and tower helpers, not the device client) |
| Files | Listing, bounded text read, write, mkdir, rename, copy/move on one device (`files.copy`), delete, streaming upload, Range-capable download |
| Jobs | List, start, inspect, fetch byte-addressed logs, stop, delete |
| Terminal | Shared WebSocket PTY sessions with auto-reconnect, resize, attach and explicit close |
| Logs | Search and filter master and agent lines, follow a trace (powers the Logs page) |

## Verification

Type-check, tests and build run with the commands in
[implementation-notes.md](implementation-notes.md); the client unit tests are
part of that suite.
