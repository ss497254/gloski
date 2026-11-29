# Gloski

A Tailnet-first control tower for Linux devices. One `gloski` master serves the
dashboard and coordinates stateless `gloski-agent` processes on every device,
including itself.

## Quick start

Prerequisites: Go 1.26+, Bun.

```bash
make build
GLOSKI_MASTER_WEB_DIR="$PWD/web/dist" bin/gloski
```

Open the dashboard, then use **Deploy agent** to install the agent on a Tailnet
device over SSH. The master then keeps that agent running and up to date: if it
stops or the device reboots, the master installs it again.

See [Control Tower](docs/tower.md) for setup and configuration.

## What it does

- **Dashboard & health** — device launchpad, conditional attention alerts, master self-test, and fleet check matrix
- **Device overview** — live stats, 1-hour metric history charts, disks, network interfaces, and top processes
- **Device tools** — files, terminal, ad-hoc jobs, saved scripts, schedules, and managed services on any device
- **Lifecycle** — deploy, stop, and restart agents from the dashboard
- **Stateless agents** — no agent-side database or credential files; the master
  holds all state
- **Fast transport** — one gRPC stream per agent (Unix socket locally, h2c over
  Tailnet remotely)

The browser talks only to the master over HTTP/WS. Master and agents use one
bidirectional gRPC stream; the agent port also answers plain HTTP health checks
on the same listener.

## Code layout

The master lives in `server/internal/master`, the device-side agent in
`server/internal/agent`, fleet state in `server/internal/fleet`, and SSH
installation in `server/internal/provisioning`. See
[Backend Architecture](docs/backend.md) for the full map.

## Configuration

| Variable | Default | Description |
|----------|---------|-------------|
| `GLOSKI_MODE` | `master` | `master` or `agent` |
| `GLOSKI_HOST` / `GLOSKI_PORT` | `127.0.0.1:8080` | Dashboard listener |
| `GLOSKI_DATA_DIR` | `~/.gloski/data` | Database, tokens, socket, known_hosts |
| `GLOSKI_MASTER_WEB_DIR` | `web/dist` | Built SPA |
| `GLOSKI_MASTER_AGENT_BINARY` | next to master | Agent binary used only when the master was built without embedded agents |
| `GLOSKI_MASTER_AGENT_GRPC_PORT` | `9090` | Remote agent gRPC port |
| `GLOSKI_API_KEY` | (none) | Optional dashboard API auth |

All settings are documented in [docs/tower.md](docs/tower.md).

## Documentation

- [Architecture Overview](docs/architecture.md)
- [Glossary](docs/glossary.md)
- [HTTP API](docs/http-api.md)
- [Data Model](docs/data-model.md)
- [Where to Change What](docs/where-to-change-what.md)
- [Control Tower](docs/tower.md)
- [Frontend](docs/frontend.md)
- [Backend](docs/backend.md)
- [SDK](docs/sdk.md)

## Acknowledgements

Patterns and a small amount of code in this project were informed by
[Beszel](https://github.com/henrygd/beszel) (MIT, © 2024 henrygd).
