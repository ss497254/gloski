# Gloski

A Tailnet-first control tower for Linux devices. One `gloski` master serves the
dashboard and coordinates stateless `gloski-agent` processes on every device,
including itself.

## Quick start

Prerequisites: Go 1.26+ and Bun, only to build.

```bash
make build
./bin/gloski
```

Open <http://127.0.0.1:8080>. The dashboard and the agent builds for every
architecture are inside the single `bin/gloski`; state goes to `./data`. To
choose a different directory, address or port:

```bash
./bin/gloski setup                      # asks a few questions, writes data/config.json
./bin/gloski -data /srv/gloski -port 1234
./bin/gloski service install -now       # optional systemd user service
```

In the repository, `make start` builds everything and runs the same binary on
port 1234 with `./data`; `make stop` stops it.

Open the dashboard, then use **Deploy agent** to install the agent on a Tailnet
device over SSH. The master then keeps that agent running and up to date: if it
stops or the device reboots, the master installs it again.

See [Control Tower](docs/tower.md) for setup and configuration.

## What it does

- **Dashboard & health** — device launchpad, conditional attention alerts, master self-test, and fleet check matrix
- **Device overview** — live stats, 5m/30m/1h metric history charts, disks, and network interfaces
- **Device tools** — files, terminal, ad-hoc jobs, saved scripts, schedules, and managed services on any device
- **Lifecycle** — deploy, stop, and restart agents from the dashboard
- **Stateless agents** — no agent-side database; the master holds all state
- **Fast transport** — one gRPC stream per agent (Unix socket locally, h2c on
  the agent port remotely, over Tailscale, LAN or bridge)

The browser talks only to the master over HTTP/WS. Master and agents use one
bidirectional gRPC stream; the agent port also carries the plain HTTP requests
used for health checks and one-time file transfers.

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
| `GLOSKI_DATA_DIR` | `./data` | Database, tokens, socket, known_hosts |
| `GLOSKI_MASTER_WEB_DIR` | (embedded) | Optional dashboard directory; the built dashboard is compiled into `gloski` |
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
- [Implementation Notes](docs/implementation-notes.md)
- [Control Tower](docs/tower.md)
- [Frontend](docs/frontend.md)
- [Backend](docs/backend.md)
- [Responsive Design](docs/responsive-design.md)
- [SDK](docs/sdk.md)

## Acknowledgements

Patterns and a small amount of code in this project were informed by
[Beszel](https://github.com/henrygd/beszel) (MIT, © 2024 henrygd).
