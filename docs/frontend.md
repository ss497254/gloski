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
| `/health` | Fleet health verdict and per-device check matrix first, then the master self-test, with copyable reports |
| `/logs` | Master and agent log lines: search, filters in the URL, live refresh, older lines on scroll, and "show whole trace" |
| `/devices/:deviceId` | Device overview inside shared Device Workspace bar: live CPU/memory/swap/disk/network stats, 6 metric history charts (including per-mount disk & load) on a real time axis with 5m/30m/1h ranges, disks & filesystems, host & network interfaces |
| `/devices/:deviceId/files` | File browser and editor: multiple open-file tabs, find/replace (`Ctrl/Cmd+F`), save (`Ctrl/Cmd+S`), syntax modes for code/config files, and "Open as text" for unknown or binary-looking files; right-click a folder to open a temporary shell in a resizable bottom drawer |
| `/devices/:deviceId/terminal` | Interactive PTY terminal with connection status; sessions survive refresh and reconnect via a stable session id |
| `/devices/:deviceId/jobs` | Script runner, assigned services, job history, and tail-first delta logs |
| `/devices/:deviceId/services` | Systemd units, failed and inactive first, with start/stop/restart |
| `/devices/:deviceId/containers` | Podman containers, stopped first, with start/stop/restart |
| `/devices/:deviceId/settings` | Device agent behaviour (disconnect policy), lifecycle controls, device info, recent activity, and removal |
| `/settings` | Preferences (theme), live Master Behaviour settings, maintenance/backups, and Control Tower runtime info |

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
  live status/platform/uptime, one row of tabs
  (`Overview | Terminal | Files | Jobs | Services | Containers | Settings`) that
  scrolls sideways on narrow screens, and inline recovery controls when offline.
  Overview streams live stats via `stats:<deviceId>` on `/api/fleet/ws` (live
  stats need no HTTP polling; history is polled slowly) alongside
  `5m | 30m | 1h` metric history charts (CPU, Memory, per-mount Disk Usage, Load
  Average, Network In/Out), a Disks & Filesystems breakdown, and Host & Network
  Interfaces; Settings manages disconnect policy, agent lifecycle actions,
  recent changes, and removal.
- **Command runner:** one form on the Jobs tab runs a new command, saves it as a
  task, service or schedule, and edits a saved script — either globally or as
  an override for just this device.
- **Files terminal:** "Open in Terminal" on a folder opens a bottom drawer on
  the Files page with a shell in that folder. It keeps no tab, URL or stored
  session; closing the drawer ends the PTY, unlike the persistent Terminal tab.
- **Request correlation:** every master API call sends an `X-Request-ID` header
  and logs request ID, method, path, duration, and redacted JSON summaries to
  the browser console so browser actions match `api id=...` lines in the master
  log.

## Navigation

The desktop and mobile sidebar groups links into labelled sections: **Fleet**
(Dashboard, Devices, Scripts, Health, Logs — with a warning/failed badge on
Health) and **Devices** when devices are known (so switching machines is one
click from anywhere), with Theme toggle and **Settings** in the footer.

## Theming

Semantic color tokens (`background`, `foreground`, `card`, `muted`, `primary`,
`success`, `warning`, `info`, `destructive`) live in the global stylesheet so
light/dark switching applies consistently. The default theme is dark, and a
pre-paint script applies the saved theme before first render to avoid flash.

## Verification

```bash
cd web
bun run type-check
bun run format:check
bun run lint
bun test
bun run build
```

An additional UI check walks every page at desktop and phone size in a headless
browser. It fails when a page throws, calls a route the master does not have,
sticks out past the right edge of the screen, or wraps the device tab bar. See
[implementation-notes.md](implementation-notes.md) for how to run it.

The production build is served directly by the master. The SPA fallback knows
the browser's route list: known routes return `200`, unknown extensionless paths
return `404` while still rendering the app's not-found view, and missing assets
or `/api/*` paths return `404`. Keep the master's route list aligned with the
router when adding a page.
