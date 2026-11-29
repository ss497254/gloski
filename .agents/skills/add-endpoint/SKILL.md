---
name: add-endpoint
description: Add or change an HTTP endpoint on the Gloski master and wire it to the dashboard. Use when the browser needs new data or a new action, or when a route's path, parameters or response shape changes.
---

# Add or change an HTTP endpoint

## Steps

1. Write the handler in `server/internal/master/`, next to the handlers for the
   same area (`device_*.go`, `deploy.go`, `script_handlers.go`, `handlers.go`).
2. Register it in `server/internal/master/routes.go` using the method-and-path
   form and `t.userAuth`, like its neighbours:

   ```go
   mux.Handle("POST /api/devices/{id}/api/things", t.userAuth(http.HandlerFunc(device.handleCreateThing)))
   ```

   Master-scoped routes are `/api/...`. Routes that act on one device are
   `/api/devices/{id}/api/...`; the master turns them into agent commands.
3. Follow the handler pattern:
   - Read a JSON body with `decodeJSON[T](w, r, maxBytes)`; it answers 415 and
     400 for you.
   - Answer with the `httpapi` helpers (`Success`, `SuccessWithMessage`,
     `BadRequest`, `NotFound`, `InternalError`), never a hand-written status.
   - Pass `r.Context()` to anything that talks to an agent, so the trace ID
     reaches the device.
   - A device that is offline or does not answer is a 502 with a plain reason.
     Fail at once; do not queue or retry silently.
   - Validate paths from the browser before use, and keep the protected-path
     rules for delete and rename.
4. If a device has to do something new, add the agent command: see the
   `change-protocol` skill.
5. Add the client call: `web/src/shared/api/` for device-scoped routes,
   `web/src/shared/tower/client.ts` for master-scoped ones. Add the types next
   to it.
6. Logging is automatic: the `api` line carries method, path, status, time and
   capped, redacted JSON bodies. Reads are `debug`, writes `info`. Do not log
   file contents or uploads. Add your own `slog.InfoContext` line only for an
   action or failure the `api` line does not explain.
7. Add a handler test beside the existing ones in `server/internal/master/`.
8. Update `docs/http-api.md` in the same change. A route that is not documented
   there is a review finding.
9. Run the `verify` skill, then call the endpoint on a scratch master
   (`live-test` skill) for both the success and the failure answer.
