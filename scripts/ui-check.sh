#!/usr/bin/env bash
# Starts a scratch master (with its local agent), walks every dashboard page at
# desktop and phone size, and fails on broken layout. Needs `make build` first.
# Screenshots are written to web/.ui-check/.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
port="${GLOSKI_UI_CHECK_PORT:-18181}"
agent_port="${GLOSKI_UI_CHECK_AGENT_PORT:-19191}"
data="$(mktemp -d)"

if [ ! -x "$root/bin/gloski" ] || [ ! -f "$root/web/dist/index.html" ]; then
  echo "ui-check: bin/gloski or web/dist is missing; run 'make build' first." >&2
  exit 2
fi

GLOSKI_DATA_DIR="$data" GLOSKI_PORT="$port" \
GLOSKI_MASTER_AGENT_GRPC_HOST=127.0.0.1 GLOSKI_MASTER_AGENT_GRPC_PORT="$agent_port" \
GLOSKI_MASTER_WEB_DIR="$root/web/dist" \
  "$root/bin/gloski" >"$data/master.log" 2>&1 &
master=$!

cleanup() {
  kill "$master" 2>/dev/null || true
  wait "$master" 2>/dev/null || true
  rm -rf "$data"
}
trap cleanup EXIT

base="http://127.0.0.1:$port"
for _ in $(seq 1 40); do
  if curl -fsS "$base/api/devices" 2>/dev/null | grep -q '"status":"online"'; then
    ready=1
    break
  fi
  sleep 0.5
done
if [ -z "${ready:-}" ]; then
  echo "ui-check: the scratch master did not come up with an online device. Its log:" >&2
  tail -20 "$data/master.log" >&2
  exit 2
fi

# One finished job so the Jobs tab and the dashboard's recent jobs are not empty.
device="$(curl -fsS "$base/api/devices" | sed -n 's/.*"devices":\[{"id":"\([^"]*\)".*/\1/p')"
curl -fsS -X POST -H 'Content-Type: application/json' -d '{"command":"echo ui-check"}' \
  "$base/api/devices/$device/api/jobs" >/dev/null

cd "$root/web"
bun scripts/ui-check.mjs "$base" "$root/web/.ui-check"
