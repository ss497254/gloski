---
name: live-test
description: Start a scratch Gloski master with agents and exercise a change end to end. Use after changing transport, agent lifecycle, jobs, files, transfers, terminal, logging or deploy code, and whenever asked to "test it live" or "try it for real".
---

# Test against a live master and agent

Unit tests have missed real bugs in this project more than once. A change to
transport, lifecycle, jobs, files or the terminal is not verified until it ran
against a real master and agent.

`scripts/live.sh` runs everything in a scratch directory on its own ports
(dashboard 18080, agent port 19090), so it cannot touch a real install.

## Steps

1. Build what you changed: `make build`. `live.sh up` warns when Go files are
   newer than `bin/gloski`; do not ignore that warning.
2. Start the master: `scripts/live.sh up`. It waits until the master's own
   device is online and prints the URL, the device IDs and the log paths.
3. Add what the change needs:
   - A second device: `scripts/live.sh agent <name>` (built from the current
     source, joins with the scratch join token).
   - A device deployed over SSH, for install, restart, update or removal:
     `scripts/live.sh sshd`, then send the `curl` it prints. The agent lands in
     `/tmp/gloski`. This is the only way to deploy on a machine with no SSH
     server and no Tailscale.
4. Exercise the change through the HTTP API (`docs/http-api.md`) or the
   dashboard at the printed URL. Examples, with `B=http://127.0.0.1:18080` and
   `D=<device id>`:

   ```bash
   curl -s $B/api/devices
   curl -s -X POST -H 'Content-Type: application/json' \
     -d '{"command":"echo ok-$((1+1))"}' $B/api/devices/$D/api/jobs
   curl -s "$B/api/devices/$D/api/jobs/<job id>/logs"
   curl -s "$B/api/devices/$D/api/files?path=/tmp"
   ```
5. Test the failure too, not only the success: stop an agent (kill the PID in
   `<live dir>/agent-<name>.pid`) and check that the action fails at once with
   a plain reason, and that the device shows `offline_reason`.
6. Read the logs for the request: see the `trace-request` skill.
7. Stop everything: `scripts/live.sh down`. Always do this; it also removes an
   agent deployed through the test SSH server.

## Traps

- The agent port binds every local unicast address. If Tailscale is absent and
  you deploy over SSH to `sshd`, set `GLOSKI_MASTER_AGENT_GRPC_URL` (for
  example `http://127.0.0.1:19090`) so the deploy knows what URL to give the
  agent.
- Never `pkill -f <pattern>`: it can match and kill the shell running it. Use
  the PID files, or `pkill -x` / `pgrep -x`.
- A terminal test that waits for a marker must compute it (`MARK-$((1+1))-END`),
  because the typed command is echoed back.
- The Vite dev server is on port 3000. The scratch master serves the built
  `web/dist`, so rebuild the frontend to see UI changes there.
- An agent built before a protocol change is refused by design; the master
  reinstalls a deployed one. A hand-started one just exits.

## Reporting

Say what you ran and what you saw: the calls, the results and the relevant log
lines. If a path could not be exercised here (a real device, Tailscale, a
32-bit ARM board), say so.
