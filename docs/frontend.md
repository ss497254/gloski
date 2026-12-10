# Frontend Architecture

The dashboard is a React single-page app built with TypeScript and Vite;
the concrete library list is in
[implementation-notes.md](implementation-notes.md). The master serves its
embedded build, or a directory on disk when `master.web_dir` is set explicitly.
The browser only talks to the master; device calls are proxied to agents over
gRPC.

## UI primitives and conventions

Shared UI primitives form the dashboard's component vocabulary; the source map
in [where-to-change-what.md](where-to-change-what.md) says where they live and
how to add one. Never call the shadcn CLI directly — it overwrites customized
badge status variants and breaks import conventions. Build-time and review
tests enforce these rules.

Prefer shared primitives and shared status indicators over hand-rolled markup
so device and check states look consistent across the sidebar, tables,
dashboard cards, and device pages.

## Routes

| Path | Purpose |
|---|---|
| `/` | Dashboard: action launchpad (devices with direct Terminal/Files/Jobs links, conditional attention alerts whose rows carry the fix button — Start agent, Diagnose, Trust new key — executed in place, recent jobs) |
| `/devices` | Device list, search/filter, lifecycle controls, wanted-vs-actual agent line per device, and agent deployment |
| `/scripts` | Fleet scripts, scheduled tasks, and managed services (per-service "not as desired" summary; last-run logs linked from each target) |
| `/health` | Fleet health verdict and per-device check matrix first (every failing row carries reason, since-when and a working action button), then configured probes with per-device results and Run now, then the master self-test (each failing line with a "what to do" and its button; a failure caused by a failed parent is shown muted under it), then the on-demand SSH access check per deployed device with its "checked at", with copyable reports |
| `/logs` | Master and agent log lines: search, filters in the URL (including error `code`), live refresh, older lines on scroll, "show whole trace" and "same error code" |
| `/devices/:deviceId` | Device overview inside shared Device Workspace bar: conditions (named observations with reason/since and fix buttons), live CPU/memory/swap/disk/network stats, one usage chart at a time in CPU/Memory/Disk/Load/Network tabs (network shows in and out together) sharing the 5m/30m/1h range selector, top processes with a Kill button (runs `kill <pid>` as a job after re-verifying the process), disks & filesystems, host & network interfaces, and the aggregated events timeline |
| `/devices/:deviceId/files` | File browser (list, grid or Miller-column views), preview and editor: inline image/audio/video/PDF preview, multiple open-file tabs, find/replace (`Ctrl/Cmd+F`), save (`Ctrl/Cmd+S`), syntax modes for code/config files, and "Open as text" for unknown or binary-looking files; right-click a folder to open a temporary shell in a resizable bottom drawer |
| `/devices/:deviceId/terminal` | Interactive PTY terminal with connection status; sessions survive refresh and reconnect via a stable session id |
| `/devices/:deviceId/jobs` | Script runner, assigned services, job history, and tail-first delta logs |
| `/devices/:deviceId/services` | The agent user's systemd units (`systemctl --user` only; system units are not managed), failed and inactive first, expandable detail, state-appropriate start/stop/restart, and journal logs (tail snapshot + refresh) |
| `/devices/:deviceId/containers` | Podman containers, stopped first, expandable detail, state-appropriate start/stop/restart, and container logs (tail snapshot + refresh) |
| `/devices/:deviceId/settings` | Agent lifecycle controls, device info, recent activity, and removal |
| `/settings` | Preferences (theme), live Master Behaviour settings (including the "Direct device-to-device transfers" switch, the structured probes editor, and per-field anchors `setting-<key>` that health actions deep-link to; pinned ones read-only with their source; only changed keys are sent), maintenance/backups, and Control Tower runtime info |

## Data flow and features

- **Fleet sync:** on load, the app detects the master, subscribes to the fleet
  WebSocket (`/api/fleet/ws`), and keeps the live device list synchronized.
- **Dashboard & health:** `/` puts devices front and center with 1-click links
  to Terminal, Files, and Jobs, plus clickable recent jobs and a conditional
  "Needs attention" strip that only appears when issues or master warnings exist.
  Health rows everywhere (dashboard issues, the fleet check matrix, the master
  self-test, the first failing diagnosis step, SSH access lines and device conditions) carry a
  reason, a since-when and one working fix button — Start/Restart agent,
  Diagnose, Trust new key, open the pinned setting, run maintenance, copy the
  command, open the logs or re-run a probe — executed in place through the
  existing calls, never prose that points at another page. Full diagnostics
  live on `/health`, combining that verdict and check matrix (devices × check
  groups, sorting red rows first while keeping skipped, stale, and never-run
  states neutral grey) with the master self-test, the configured probes, and
  the on-demand SSH access check.
- **Probes:** `/health` lists every configured native probe with each
  device's latest result (status, summary, when, how long, stale) and a
  Run now per probe and per failing matrix block; scheduled runs still pause
  while no dashboard view is active, but an explicit run always executes.
- **Devices list:** supports search, status filtering (`All`, `Online`,
  `Offline`), sorting, inline SSH/host-key actions, direct Terminal/Files/Jobs
  shortcuts, a wanted-vs-actual agent line (wanted: running/stopped from the
  deployment; actual: connected or the plain offline reason), and connection
  chain diagnosis.
- **Device workspace & overview:** `/devices/:deviceId/*` shares one top bar
  with a device switcher dropdown (preserving the current tab across switches),
  live status/platform/uptime, one row of tabs
  (`Overview | Terminal | Files | Jobs | Services | Containers | Settings`) that
  scrolls sideways on narrow screens, and inline recovery controls when offline.
  Overview streams live stats via `stats:<deviceId>` on `/api/fleet/ws` (live
  stats need no HTTP polling; history is polled slowly). It opens with a
  Conditions card (named observations with status, reason, message and
  since-when, computed from cached facts, each offering its fix button), then
  one usage chart at a time — CPU, Memory, per-mount Disk, Load and Network
  (in and out together) as tabs sharing the `5m | 30m | 1h` range selector,
  with each chart's warn threshold shown in its subtitle — followed by top
  processes with a Kill button (the process is re-verified by pid, name and
  user immediately before `kill <pid>` runs as an ordinary job), a Disks &
  Filesystems breakdown, Host & Network Interfaces, and an Events timeline
  aggregating device actions, problem jobs, failed deployments, the offline
  transition and failing checks; Settings manages agent lifecycle actions,
  recent changes, and removal.
- **Command runner:** one form on the Jobs tab runs a new command, saves it as a
  task, service or schedule, and edits a saved script — either globally or as
  an override for just this device.
- **Scripts & services:** `/scripts` and the Jobs tab's assigned-services list
  show, per target, the retry countdown while backing off, the consecutive
  failure count, when it started, and the service health state (healthy,
  failing with its reason, unknown, or restarted) when a healthcheck script
  is configured. An Attention filter and banner collect crash-looping and
  backing-off targets, and each service card summarises targets that are not
  as desired. Start and Restart record the desired state while a device is
  offline and take effect on reconnect, exactly like Stop. The script dialog
  edits the command and any healthcheck script in a proper code editor
  (Monaco on desktop, CodeMirror on mobile).
- **Files copy and move:** Copy, Cut and Paste in the item menu (right-click,
  long-press on touch), the selection bar and the toolbar (Paste shows while the
  clipboard holds items); `Ctrl/Cmd+C`, `X`, `V`, `A`, `Delete`, `F2` and
  `Escape` on the list; `Ctrl/Cmd`-click toggles and `Shift`-click selects a
  range. On desktop, drag items onto a folder row or a breadcrumb to move them;
  hold `Ctrl`/`Alt` to copy (the target shows "Move here" / "Copy here"). The
  clipboard remembers the source device; a copy stays on the clipboard after a
  paste, while a cut is used up once the move completes and failed items stay
  to retry. One paste path serves the clipboard
  and drops: a `409 file_exists` opens the conflict dialog; a same-device paste
  shows a progress toast and per-item failures.
- **Files across devices:** Paste on another device than the clipboard's
  (on a phone: copy, switch device with the device switcher, Paste) sends
  `source_device` and the master answers 202 with a background file
  operation. The status bar says when the clipboard is from another device;
  a cut is cleared once the move starts. Operations live in the dashboard's
  in-memory file-operation store, filled by `GET /api/file-ops` and
  `file_op.updated` events on the `file_ops` topic; a finished operation that
  changed the open folder (destination, or the source folder after a move)
  reloads it. The toolbar's transfers button (spinner and count while any run)
  opens the transfers panel: items, source -> target device, byte progress,
  files done, current file, a "direct" or "via master" badge with the reason
  for the master path, per-item errors and skips, Cancel.
- **Files split view (desktop only):** the toolbar's split button shows a
  second full explorer pane with its own device picker and folder: the same
  toolbar, sort, filter, preview/editor, rename, delete and clipboard as the
  main pane. Clicking or focusing a pane makes it active (ringed; only the
  active pane handles keys); Tab switches panes, F5 copies and F6 moves the
  selection to the other pane. Dragging between panes moves on the same
  device and copies across devices (Ctrl/Alt forces copy, Shift forces
  move), onto a folder row or the list's empty area. Same device uses the
  same-device copy; two devices start a file operation. Drags record their
  source pane and device. Both folders and the second pane's device are in
  the URL (`?path=`, `?path2=`, `?device2=`), its toggle and each pane's
  sort/view are remembered, and the last folder per pane and device is kept
  in memory so switching device tabs (Files → Terminal → Files) or devices
  restores where that pane left off.
- **Files columns view:** the view toggle cycles List → Grid → Columns.
  Columns are Finder-style Miller columns derived from the current folder:
  one column per ancestor, opening a folder appends its column (and
  truncates deeper ones), opening a file shows it in the preview. Columns
  are always folders-first and name-sorted, show compact name-only rows,
  and keep their own checked items; the filter/sort row and pane keyboard
  shortcuts (except Tab between split panes, paste, Alt+Up and `?`) do not
  apply there.
  When columns no longer fit the pane width (narrow pane, split view,
  preview open, phone), the earliest columns hide and the deepest stays
  fully in view; hidden ancestors remain reachable from the breadcrumb.
  Cross-device copies between columns go through the clipboard.
- **Files list polish:** list view has sortable Name/Size/Modified column
  headers (folders always first; Permissions and Owner columns on wide
  screens, fed by the agent listing's mode/owner/group), a show/hide hidden
  files toggle (per pane, shown by default), and scroll position remembered
  per folder in memory. Keyboard: Shift+Arrows/Home/End extend the selection
  from a fixed anchor (and can shrink it), PageUp/PageDown by screenful,
  type-ahead by name prefix within 500 ms, Alt+Up to the parent, and `?`
  opens the shortcuts dialog; grid arrows move by the measured column count.
- **File preview:** choosing a file opens it beside the list on desktop and in
  place of the list on a phone, with a tab per open file. Images, audio, video
  and PDFs render inline; text and code open in the editor; an unknown or
  binary-looking file shows its size with Download and Open as text. A
  non-media file above the large-file threshold warns first, offering Download
  instead or Open anyway. On desktop the preview is resizable by dragging its edge or with the
  arrow, Home and End keys, and can go full screen; Escape leaves full screen.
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

Type-check, tests, build and the automated UI check run with the commands in
[implementation-notes.md](implementation-notes.md). The UI check walks every
page at desktop and phone size in a headless browser and fails when a page
throws, calls a route the master does not have, sticks out past the right edge
of the screen, or wraps the device tab bar.

The production build is served directly by the master. The SPA fallback knows
the browser's route list: known routes return `200`, unknown extensionless paths
return `404` with the SPA body (the app then redirects to the dashboard), and
missing assets or `/api/*` paths return `404`. Keep the master's route list
aligned with the router when adding a page.
