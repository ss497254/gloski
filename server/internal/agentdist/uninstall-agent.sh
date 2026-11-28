#!/bin/sh
# Gloski agent uninstaller. MODE=remove deletes everything the installer put
# on the device; MODE=stop only stops the agent.
set -u

DIR=@@DIR@@
MODE=@@MODE@@

STATE=not-running
stop_pid_file() {
  [ -f "$1" ] || return 0
  pid=$(cat "$1" 2>/dev/null)
  if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
    kill "$pid" 2>/dev/null
    i=0
    while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do
      sleep 0.1 2>/dev/null || sleep 1
      i=$((i + 1))
    done
    kill -9 "$pid" 2>/dev/null
    STATE=stopped
  fi
  rm -f "$1"
}

stop_detached_services() {
  svc_root=$1
  [ -d "$svc_root" ] || return 0
  for meta in "$svc_root"/*/meta.json; do
    [ -f "$meta" ] || continue
    pid=$(tr '{},' '\n' < "$meta" 2>/dev/null | sed -n 's/^"pid":[[:space:]]*\([0-9][0-9]*\)$/\1/p' | head -n 1)
    start=$(tr '{},' '\n' < "$meta" 2>/dev/null | sed -n 's/^"start_time":[[:space:]]*\([0-9][0-9]*\)$/\1/p' | head -n 1)
    [ -n "$pid" ] && [ "$pid" -gt 1 ] 2>/dev/null || continue
    if kill -0 "$pid" 2>/dev/null; then
      if [ -n "$start" ] && [ -r "/proc/$pid/stat" ] && command -v awk >/dev/null 2>&1; then
        actual=$(awk -F') ' '{split($NF, f, " "); print f[20]}' "/proc/$pid/stat" 2>/dev/null || true)
        [ "$actual" = "$start" ] || continue
      fi
      kill -TERM -"$pid" 2>/dev/null || kill -TERM "$pid" 2>/dev/null || true
      i=0
      while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 50 ]; do
        sleep 0.1 2>/dev/null || sleep 1
        i=$((i + 1))
      done
      kill -KILL -"$pid" 2>/dev/null || kill -KILL "$pid" 2>/dev/null || true
    fi
  done
}

stop_pid_file "$DIR/agent.pid"
stop_pid_file /tmp/gloski-agent.pid

if [ "$MODE" = remove ]; then
  stop_detached_services "$DIR/data/services"
  stop_detached_services /tmp/gloski-services
  rm -rf /tmp/gloski-services
  rm -rf /tmp/gloski-agent /tmp/gloski-agent.env /tmp/gloski-agent.log /tmp/gloski-agent-data /tmp/gloski-agent.upload
  case "$DIR" in
    "" | / | /tmp | /home | /root | /usr | /etc | /var) echo "refusing to remove $DIR" >&2 ;;
    *) rm -rf "$DIR" ;;
  esac
  echo "GLOSKI_UNINSTALLED state=$STATE"
else
  echo "GLOSKI_STOPPED state=$STATE"
fi
