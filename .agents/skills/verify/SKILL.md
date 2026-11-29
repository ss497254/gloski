---
name: verify
description: Run Gloski's build, test and formatting checks after changing code. Use before saying a change is done, before a review or commit, and whenever asked to "run the checks" or "make sure nothing is broken".
---

# Verify a change

Run the checks that match what changed, read the output, and report failures
with the output. Do not say "done" on the strength of a build alone.

## Everything at once

```bash
scripts/review-checks.sh
```

Read-only. Runs whitespace, gofmt, `go vet`, `go test ./...`, and the frontend
type-check, tests and build, and prints reminders when the protocol or the
routes changed. Exit code is the number of failed checks.

## By area

| Changed | Run |
|---|---|
| Go | `gofmt -l <files>` (must print nothing), then `cd server && go vet ./... && go test ./...` |
| Go with goroutines, locks, streams | also `cd server && go test -race ./internal/...` |
| `agent.proto` | regenerate first; see the `change-protocol` skill |
| Frontend | `cd web && bun run type-check && bun run test && bun run build` |
| Any page or component | `make build && make ui-check` (every page at desktop and phone size), then the `ui-test` skill for the flow you changed |
| Transport, lifecycle, jobs, files, terminal | all of the above, then the `live-test` skill |

`make build` builds the master with the agents for three architectures embedded
and the frontend. If `make` is missing, the direct commands are in the
`Makefile`.

## Known results that are not your bug

- `TestInstallOverSSH` and `TestChangedHostKeyIsReportedAndCanBeTrusted` fail
  on a machine with no SSH server. `review-checks.sh` already treats these two
  as an environment failure. Any other failing test is real.
- `bun run build` runs `tests/ui-conventions.test.ts` first. A failure there
  means a UI convention was broken; see the `change-ui` skill.

## Reporting

State which checks ran and which did not. If a check was skipped (no browser
for `ui-check`, no live run), say so plainly.
