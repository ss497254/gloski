---
name: trace-request
description: Follow one request, job or failure through the Gloski master and agent logs using its trace ID. Use when debugging why an action failed, hung or did nothing, when a device went offline, or when asked "what happened to this request".
---

# Trace a request through master and agent

Every browser request has a trace ID. It is the `X-Request-ID` response header,
it is on the master's `api` log line, on each command the master sends to an
agent, and on the agent's lines for that command. Agents ship their lines to
the master every 2 seconds, so one query returns the whole story.

## Steps

1. Get the trace ID:
   - from a call you make: `curl -si ... | grep -i x-request-id`
   - from the browser console arrows (`[gloski] ->` and `<-`)
   - from the Logs page (`/logs`), or by searching:
     `curl -s "$B/api/logs?q=<text>&level=warn"`
2. Read the trace, newest first:

   ```bash
   curl -s "$B/api/logs?trace=<id>"
   ```

   Wait about 3 seconds after the action so the agent's lines have arrived.
3. Read it bottom to top: the master's `api` line (method, path, status, capped
   bodies), `agent command sent`, then the agent's `command received` and its
   result or `command failed`.

Other filters on `GET /api/logs`: `device`, `source` (`master` or `agent`),
`level` (lowest level returned), `q`, `before` (an entry `id`, for paging) and
`limit` (default 200, max 1000). The full contract is in `docs/http-api.md`.

## When lines are missing

- Reads and polling are logged at `debug`. Start the master with
  `GLOSKI_LOG_LEVEL=debug` to see them; `scripts/live.sh` already does.
- No agent lines at all: the command never reached the agent. Check the device's
  `status`, `offline_since` and `offline_reason` in `GET /api/devices/<id>`,
  then `POST /api/devices/<id>/diagnose`.
- The master's own output is also in its stdout log, and all stored lines are
  in `<data_dir>/logs.db` (7 days, 500,000 lines).
- File contents, uploads and terminal traffic are never logged, by design.

## When you add code

Make new code traceable: log with `slog.InfoContext(ctx, "message", "key",
value)` using the keys in `server/internal/logger` (`trace`, `device`,
`request`, `job`), and pass the request context to anything that talks to an
agent. Actions and failures are `info` or above; reads and polling are `debug`.
