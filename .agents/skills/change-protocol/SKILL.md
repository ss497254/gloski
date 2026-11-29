---
name: change-protocol
description: Change the master-agent gRPC protocol or add a command the master sends to agents. Use for any edit to server/proto/agentv1/agent.proto, a new MasterMessage or AgentMessage kind, or a new thing the dashboard asks a device to do.
---

# Change the master-agent protocol

Master and agent are built from the same source but run on different machines
and are updated at different moments. A careless protocol change leaves devices
unable to talk to the master, which is the failure this project exists to
remove.

## Steps

1. Edit `server/proto/agentv1/agent.proto`.
2. Regenerate the checked-in code with `make proto`. The generated files must
   match the pinned tool versions byte for byte (protoc 3.21.12,
   `protoc-gen-go` v1.36.6, `protoc-gen-go-grpc` v1.5.1); `AGENTS.md` has the
   `PATH` for the development machine. Never edit `*.pb.go` by hand.
3. Decide whether old and new can still talk. If not (a field changed meaning
   or type, a message was removed or renumbered, or an old agent would
   mishandle a new command), raise `ProtocolVersion` in
   `server/proto/agentv1/version.go`. The master refuses agents with another
   value; the refused agent exits and the lifecycle installs the master's own
   build. Adding an optional field that old agents can ignore needs no bump.
4. Master side: send the command and wait for the answer in
   `server/internal/master/agentstream/`. Pass the request context so the trace
   ID travels in `MasterMessage.trace_id`.
5. Agent side: handle it in `server/internal/agent/`.
6. If the browser needs it, add the HTTP endpoint: see the `add-endpoint` skill.
7. Update `docs/backend.md`, and `docs/glossary.md` for a new term.
8. Run the `verify` skill with `-race`, then the `live-test` skill with both
   the local agent and a second agent.

## Rules that must hold

- One `SendMsg` at a time on a gRPC stream.
- A slow file transfer or a slow browser must not delay heartbeats, jobs or
  terminals.
- No file contents on the stream. Downloads and uploads use a `FileTransfer`
  with a one-time id and one HTTP request to `/agent/transfer/{id}` on the
  agent port. Never bring back `READ_AT` / `WRITE_AT`. Listing, stat, rename,
  delete and the editor's bounded text reads stay on gRPC.
- An action on an offline device fails at once and says why. No queueing, and
  no running the task over SSH instead.
- Agents keep no durable state.
