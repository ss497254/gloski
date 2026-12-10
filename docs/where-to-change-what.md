# Where to change what

A map for people working on the code. The main docs describe behaviour and
design; [implementation-notes.md](implementation-notes.md) records exact code
locations, symbols and tunables, and this page gives the workflows for common
changes.

## Subsystems

| Area | Where |
|---|---|
| Master HTTP API, dashboard summary, self-test, lifecycle loop | `server/internal/master/` |
| Master-side gRPC agent stream & command dispatch | `server/internal/master/agentstream/` (`server.go` service setup, `connect.go` registration/stream/dispatch, `reconcile.go` reconnect job settling, `commands.go` jobs, `policy.go` grace/stats pushes, `device_commands.go` device work, `requests.go` send/wait plumbing, `session.go` per-connection state) |
| Device-side agent runtime (jobs, files, transfers, terminal, probes) | `server/internal/agent/` |
| gRPC protocol definitions and generated code | `server/proto/agentv1/` |
| SQLite migrations (baseline v1) | `server/internal/database/` |
| Devices, deployments, and fleet events | `server/internal/fleet/` |
| SSH installation and scripts | `server/internal/provisioning/`, `server/internal/agentdist/` |
| Jobs, checks/probes, metrics, actions | `server/internal/jobs/` (`store.go` state, `logs.go` output, `queries.go` lists), `server/internal/checks/`, `server/internal/metrics/`, `server/internal/actions/`, `server/internal/scripts/` (`store.go` definitions, `targets.go` per-device state) |
| Filesystem policy & operations; direct device-to-device transfers | `server/internal/files/`, `server/internal/peertransfer/` |
| System stats collection | `server/internal/system/` |
| Config defaults and env overrides; which live settings a file or env var pins | `server/internal/config/` (`pins.go`) |
| Live settings (Settings page) | `server/internal/master/tower_settings.go`, `tower_settings_validate.go`, `web/src/features/dashboard/hooks/useSettingsForm.ts`, `web/src/features/dashboard/components/settings/`, `web/src/features/dashboard/pages/SettingsPage.tsx` |
| Error codes (API body, logs, health lines) | `server/internal/errcode/errcode.go` |
| Health checks: self-test, Network & SSH, SSH access per device | `server/internal/master/selftest.go`, `selftest_checks.go`, `health.go`, `health_access.go`, `server/internal/provisioning/probe.go` (`Access`) |
| Health actions, conditions, events, fleet probes, service healthchecks | `server/internal/master/health_action.go`, `device_conditions.go`, `probes.go`, `healthcheck.go`, `dashboard.go`, `check_matrix.go`; `web/src/shared/components/HealthActionButton.tsx`, `web/src/features/dashboard/components/ProbesCard.tsx` |
| HTTP compression, embedded builds, master wiring | `server/internal/httpapi/gzip.go`, `server/internal/master/spa.go`, `server/internal/agentdist/`, `server/internal/master/wiring.go`, `server/cmd/gloski/main.go` |
| Logging setup, log storage and the logs endpoint | `server/internal/logger/`, `server/internal/logstore/`, `server/internal/master/logs.go` |
| Instrumentation level, spans and caller capture | `server/internal/observability/`, `server/internal/logger/span.go`, `server/internal/httpapi/logging.go`, `server/internal/master/tower_settings.go`, `tower_settings_validate.go` |
| Backup and offline restore | `server/internal/master/backup.go`, `restore.go`, `maintenance.go`, `cmd/gloski/main.go` |
| Frontend router, navigation, pages, and feature modules | `web/src/App.tsx`, `web/src/app/`, `web/src/features/` |
| Frontend API clients | `web/src/shared/api/`, `web/src/shared/tower/` |
| Shared UI primitives | `web/src/ui/` (add with `scripts/add-shadcn.sh`) |
| Embedded dashboard assets | `server/internal/webui/` |

## Common workflows

- **Add a browser endpoint:** implement and register the route in
  `server/internal/master/`, add the client call in `web/src/shared/api/`
  (device-scoped) or `web/src/shared/tower/` (master-scoped), and update
  [http-api.md](http-api.md).
- **Add an agent command:** update `server/proto/agentv1/agent.proto`,
  regenerate with `make proto`, wire the master send/wait in
  `server/internal/master/agentstream/`, handle the command in
  `server/internal/agent/`, and update [backend.md](backend.md) /
  [http-api.md](http-api.md).
- **Add a frontend page:** add the feature page under `web/src/features/`,
  register its route and navigation entry, keep the master's SPA route list
  aligned, and update [frontend.md](frontend.md).
- **Change the database schema:** append a numbered migration to
  `server/internal/database/migrations.go` (the baseline is v1), update the
  owning store package, and update [data-model.md](data-model.md).
- **Add a configuration setting:** add the field, env override, and default in
  `server/internal/config/`, add a config test, and update [tower.md](tower.md)
  and [backend.md](backend.md).

## Verification

```bash
make build
cd server && go test ./...
cd server && go test -race ./internal/...
cd web && bun run type-check && bun run test && bun run build
make ui-check   # after a UI change: every page at desktop and phone size
```

Also verify transport, lifecycle, job, file, or terminal changes against a
live master and agent before committing.
