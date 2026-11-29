---
name: change-ui
description: Add or change a dashboard page, component or shadcn primitive in the Gloski frontend. Use for any work under web/src, including new pages, new routes, new UI primitives and layout or responsive fixes.
---

# Change the dashboard

The frontend is React 19, TypeScript, Vite, Tailwind v4 and shadcn, managed
with Bun, in `web/`. Read `docs/frontend.md` and `docs/responsive-design.md`
before a larger change.

## Where things go

| What | Where |
|---|---|
| A feature's pages, components, hooks | `web/src/features/<feature>/` |
| Shared components and hooks | `web/src/shared/components/`, `web/src/shared/hooks/` |
| shadcn primitives | `web/src/ui/` |
| Device-scoped API calls | `web/src/shared/api/` |
| Master-scoped API calls | `web/src/shared/tower/` |

## A new page

1. Add `web/src/features/<feature>/pages/<Name>Page.tsx`.
2. Add the route in `web/src/App.tsx` and the nav item in
   `web/src/app/navigation.ts`.
3. Add the route to `isAppRoute` in `server/internal/master/spa.go`. The master
   answers 404 for a path it does not know, so a missed entry breaks reload and
   deep links in production while the dev server still works.
4. Update `docs/frontend.md`.
5. Add the page to the `pages` list in `web/scripts/ui-check.mjs`.

## A new primitive

Run `scripts/add-shadcn.sh <name>` from the repository root. Never call
`bunx shadcn@latest add` yourself: it imports `cn` from an npm package, re-adds
that package, and overwrites `button.tsx`, `input.tsx` and `badge.tsx`, losing
the Badge status variants. If a generated file exports a `cva` variant beside a
component, move the variant into its own file (see `toggle-variants.ts`); do
not silence the lint rule.

## Conventions

- Use an existing primitive before writing markup by hand: form labels and
  selects, alerts, breadcrumbs, progress, empty states, status dots and badges.
- Use primitive props, not overrides: `ToggleGroup` `spacing` (not `gap-*`),
  `BreadcrumbPage` for the current crumb. Keep the fixed heights and `bg-muted`
  container of `TabsList` / `TabsTrigger`.
- `Alert` defaults to `role="alert"`. Keep that for errors and warnings; set
  `role="status"` for informational and in-progress messages.
- Do not name a folder `logs`: `web/.gitignore` ignores it, which also hides it
  from Tailwind. That is why the Logs page lives in `features/logviewer/`.
- When a call fails, show the reason the server gave. An offline device is a
  normal state with a plain explanation, not a blank panel or a spinner.

## Check

```bash
cd web && bun run type-check && bun run test && bun run lint && bun run build
make build && make ui-check
```

`bun run build` first runs `tests/ui-conventions.test.ts`, which fails on the
shadcn mistakes above. `make ui-check` walks every page at desktop and phone
size in headless Chromium against a scratch master and writes screenshots to
`web/.ui-check/`; look at the ones for the pages you changed. To click through
a flow on one page, use the `ui-test` skill (`scripts/ui.sh`). The dev server is
`bun run dev` on port 3000 and proxies the API to a master on `127.0.0.1:8080`.
