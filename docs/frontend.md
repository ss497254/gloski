# Frontend Architecture

The dashboard is a React 19 single-page app served by the master from
`web/dist`. The browser only talks to the master; device calls are proxied to
agents over gRPC.

## Tech stack

| Technology | Purpose |
|---|---|
| React 19 + TypeScript | UI |
| Vite | Dev server and production build |
| TailwindCSS v4 | Styling via semantic theme tokens |
| shadcn/ui + Radix | UI primitives (buttons, cards, tables, badges, alerts, dialogs, menus, tooltips) |
| Zustand + Valtio | Persisted UI settings and reactive fleet device state |
| lucide-react | Icons |
| xterm.js | Terminal emulator |
| Chart.js | Device metric history charts |
| TanStack Virtual | Renders only the visible rows of the Logs list |

## UI primitives and conventions

Shared UI primitives live in `web/src/ui/`. Always add new primitives with
`scripts/add-shadcn.sh <name>` from the repository root — never call the
shadcn CLI directly, because it overwrites customized badge status variants and
breaks import conventions. Build-time and review tests enforce these rules.

Prefer shared primitives and shared status indicators over hand-rolled markup
so device and check states look consistent across the sidebar, tables,
dashboard cards, and device pages.

## Routes

| Path | Purpose |
|---|---|
| `/` | Dashboard: action launchpad (devices with direct Terminal/Files/Jobs links, conditional attention alerts, recent jobs) |
| `/devices` | Device list, search/filter, lifecycle controls, and agent deployment |
| `/scripts` | Fleet scripts, scheduled tasks, and managed services |
| `/health` | Fleet health verdict and per-device check matrix first, then the master self-test (passing sections collapsed) |
| `/logs` | Every log line from the master and the agents, newest first: search, level/device/source filters kept in the URL (`/logs?trace=<id>`, `/logs?device=<id>`), live updates every 3 seconds, older lines loaded on scroll, and a detail view per line with "Show whole trace" |
| `/devices/:deviceId` | Device overview inside shared Device Workspace bar: live CPU/memory/swap/disk/network stats, 6 metric history charts (including per-mount disk & load), top processes by CPU or memory (refreshed every 5 seconds), disks & filesystems, host & network interfaces |
| `/devices/:deviceId/files` | File browser and editor: collapsible sidebar, multiple open-file tabs, Monaco on desktop (lazy-loaded; find/replace, minimap, highlighting) and CodeMirror on mobile, save (`Ctrl/Cmd+S`), "Open as text" for unknown or binary-looking files, and pinned folders kept per device in the browser (`localStorage`, not on the master) |
| `/devices/:deviceId/terminal` | Interactive PTY terminals shared across browsers: the device owns sessions, all attached browsers see the same output and can type, and sessions stay alive until closed explicitly. On touch screens a key row adds Ctrl (sticky), Esc, Tab, arrows, `^C` and `^D` |
| `/devices/:deviceId/jobs` | Script runner, assigned services, job history, and tail-first delta logs |
| `/devices/:deviceId/services` | Systemd units, failed and inactive first, with start/stop/restart |
| `/devices/:deviceId/containers` | Rootless Podman containers, stopped first, with start/stop/restart |
| `/devices/:deviceId/settings` | Device agent behaviour (disconnect policy), lifecycle controls, device info, recent activity, and removal |
| `/settings` | Preferences (theme), live Master Behaviour settings, maintenance/backups, and Control Tower runtime info (`/settings?tab=health` redirects to `/health`) |

`/fleet/*` and `/servers/*` URLs redirect to the `/devices/*` routes for old
bookmarks.

## Data flow and features

- **Fleet sync:** on load, the app detects the master, subscribes to the fleet
  WebSocket (`/api/fleet/ws`), and keeps the live device list synchronized.
- **Dashboard & health:** `/` puts devices front and center with 1-click links
  to Terminal, Files, and Jobs, plus clickable recent jobs and a conditional
  "Needs attention" strip that only appears when issues or master warnings exist.
  Full diagnostics live on `/health`, combining the master self-test, fleet
  health verdict, and the check matrix (devices × check groups, sorting red rows
  first while keeping skipped, stale, and never-run states neutral grey).
- **Devices list:** supports search, status filtering (`All`, `Online`,
  `Offline`), sorting, inline SSH/host-key actions, direct Terminal/Files/Jobs
  shortcuts, and connection chain diagnosis.
- **Device workspace & overview:** `/devices/:deviceId/*` shares one top bar
  with a device switcher dropdown (preserving the current tab across switches),
  live status/platform/uptime, one row of tabs (`Overview | Terminal | Files | Jobs | Services | Containers | Settings`)
  that scrolls sideways on narrow screens, and inline recovery controls when offline. Overview streams live stats
  via `stats:<deviceId>` on `/api/fleet/ws` (with zero HTTP polling) alongside
  `5m | 30m | 1h` metric history charts (CPU, Memory, per-mount Disk Usage, Load
  Average, Network In/Out), a Disks & Filesystems breakdown, and Host & Network
  Interfaces; Settings manages disconnect policy, agent lifecycle actions,
  recent changes, and removal.
- **Request correlation:** every API call, master-level or device-scoped, sends an `X-Request-ID` header
  and logs request ID, method, path, duration, and redacted JSON summaries to
  the browser console so browser actions match `api` lines with the same `trace` in the master
  log.

## Navigation

The desktop and mobile sidebar groups links into labelled sections: **Fleet**
(Dashboard, Devices, Scripts, Health, Logs — with a warning/failed badge on Health)
and **Devices** (always accessible so switching machines is one click from
anywhere), with Theme toggle and **Settings** in the footer.

## Theming

Semantic color tokens (`background`, `foreground`, `card`, `muted`, `primary`,
`success`, `warning`, `info`, `destructive`) live in the global stylesheet so
light/dark switching applies consistently. The default theme is dark, and a
pre-paint script applies the saved theme before first render to avoid flash.

## Jobs runner

The command runner on a device's Jobs tab is one form that runs a new
command, saves it as a task, service or schedule, and edits a saved script
(for every device, or as an override for this one). It is split by job:

| File | Holds |
|---|---|
| `features/jobs/components/JobForm.tsx` | Header, command box, layout |
| `features/jobs/components/JobFormOptions.tsx` | Working directory, name, schedule, service settings |
| `features/jobs/components/JobFormActions.tsx` | Which buttons show for the form's current state |
| `features/jobs/hooks/useJobRunner.ts` | Form state and the actions behind the buttons |
| `features/jobs/lib/saved-script.ts` | The API calls that create, update, override and (re)start a script |
| `features/jobs/lib/script-run.ts` | Small shared rules: run mode, "is this service up", reporting a run result |

## Verification

```bash
cd web
bun run type-check
bun run format:check
bun run lint
bun run test
bun run build
```

`make ui-check` (after `make build`) starts a scratch master and walks every page
at desktop and phone size in headless Chromium. It fails when a page throws,
calls a route the master does not have (404), sticks out past the right edge of
the screen, or wraps the device tab bar. Screenshots land in `web/.ui-check/`.
It needs a Chromium that Playwright can drive: set `CHROME_PATH`, or run
`bunx playwright-core install chromium` once.

The production build is served directly by the master. Known browser routes are
kept in sync between the router and the master's SPA handler so known routes
return `200`, unknown extensionless paths return `404` while still rendering
the SPA not-found flow, and missing assets or `/api/*` routes return `404`.
