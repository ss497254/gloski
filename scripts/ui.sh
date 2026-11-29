#!/bin/sh
# Open one dashboard page in headless Chromium, act on it like a user, and get
# back a screenshot, the page text, console errors and failed API calls.
# Uses the scratch master from scripts/live.sh (start it with `live.sh up`), or
# any master named in GLOSKI_UI_BASE.
#
#   scripts/ui.sh <path> [--phone] [step...]
#   scripts/ui.sh /devices/{device}/jobs 'fill=textarea=echo hi' 'click=text=Run' 'expect=hi'
#
# Steps and selectors are described at the top of web/scripts/ui-drive.mjs.
# Output goes to web/.ui-check/. For every page at both sizes use `make ui-check`.
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
base="${GLOSKI_UI_BASE:-http://127.0.0.1:${GLOSKI_LIVE_PORT:-18080}}"

if [ "$#" -eq 0 ]; then
	sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
fi
if ! curl -fsS "$base/api/health" >/dev/null 2>&1; then
	echo "ui: no master answers at $base; run 'scripts/live.sh up' first (after 'make build')." >&2
	exit 2
fi

path=$1
shift
cd "$root/web"
exec bun scripts/ui-drive.mjs "$base" "$path" "$@"
