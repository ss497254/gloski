---
name: ui-test
description: Look at and operate the Gloski dashboard in a real headless browser - open a page, click, type, and get a screenshot, the page text, console errors and failed API calls. Use after any frontend change, to reproduce a UI bug, to check phone layout, and whenever asked to "test the UI", "check how it looks" or "try it in the browser".
---

# Test the dashboard in a browser

Type-check and unit tests do not show whether a page works. Use the browser
before saying a UI change is done. You cannot see the screen, so every run
writes a screenshot and the page's visible text: read both.

## Set up

```bash
make build            # the scratch master serves web/dist, so rebuild after UI edits
scripts/live.sh up    # scratch master on http://127.0.0.1:18080
```

`cd web && bun run build` is enough when only the frontend changed. Needs a
Chromium: set `CHROME_PATH`, or run `bunx playwright-core install chromium`
once in `web/`.

## One page, like a user: `scripts/ui.sh`

```bash
scripts/ui.sh <path> [--phone] [step...]
```

`{device}` in the path or a step becomes the first online device ID. Steps run
in order; the first failing step stops the run with exit code 1.

| Step | Does |
|---|---|
| `click=<selector>` | click |
| `fill=<selector>=<value>` | replace an input's content |
| `type=<text>` | type into whatever has focus (terminal, code editor) |
| `press=<key>` | `Enter`, `Escape`, `Control+a` |
| `wait=<ms>`, `waitfor=<selector>` | wait a fixed time, or until visible |
| `expect=<text>` | fail unless the page shows the text |
| `text=<selector>` | print an element's text |
| `shot=<name>` | extra screenshot at this point |

A selector is any Playwright selector. Prefer what the user sees:
`text=Run`, `role=button[name="Run"]`, `[aria-label="Close"]`; fall back to CSS.

Examples:

```bash
scripts/ui.sh /                                   # just look at the dashboard
scripts/ui.sh /devices/{device}/files --phone     # phone layout
scripts/ui.sh /devices/{device}/jobs \
  'click=textarea, .cm-content, .monaco-editor' 'type=echo ui-$((40+2))' \
  'click=role=button[name="Run"]' 'expect=ui-42'  # run a job and see its output
```

Output, in `web/.ui-check/`:

- `drive-final.png` (`drive-phone-final.png` with `--phone`): open it and look.
- `drive-final.txt`: the visible text, quick to search.
- `note` lines: console errors and every response of 400 or above, with its
  `trace=` ID. Feed that ID to the `trace-request` skill to see what the master
  and the agent did.
- `FAIL` lines: a failed step, an uncaught error, or the error boundary.

## Every page at once: `make ui-check`

Walks all pages at desktop and phone size against its own scratch master and
fails on an uncaught error, the error boundary, an API 404, content sticking
out past the right edge, or a wrapped device tab bar. Run it after a layout or
shared-component change. When you add a page, add it to the `pages` list in
`web/scripts/ui-check.mjs`.

## What to check

- The changed page at desktop **and** `--phone`.
- The states, not only the happy one: empty, loading, an error from the server,
  and an offline device (stop an extra agent started with
  `scripts/live.sh agent <name>`; the page must say why, in plain words).
- An expected value must be computed (`$((40+2))`), never typed literally,
  because the typed command is itself shown on the page.
- A marker like `expect=` proves the text exists, not that it looks right.
  Open the screenshot.

## Limits

This checks one flow you script. It does not replace unit tests in
`web/tests/` for logic, and it runs Chromium only. Say which pages, sizes and
states you actually checked. Finish with `scripts/live.sh down`.
