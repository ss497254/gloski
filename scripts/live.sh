#!/bin/sh
# A scratch master for live testing, with its own data directory and ports, so
# it never touches a real install. Used by people and by coding agents; see
# .agents/skills/live-test/SKILL.md for what to check once it is up.
#
#   scripts/live.sh up            start the master (and its local agent)
#   scripts/live.sh agent <name>  start one more agent that joins the master
#   scripts/live.sh sshd          start the test SSH server, to deploy over SSH
#   scripts/live.sh status        print the URL, devices and log locations
#   scripts/live.sh down          stop everything and delete the scratch data
#
# Settings: GLOSKI_LIVE_DIR (default /tmp/gloski-live), GLOSKI_LIVE_PORT
# (18080), GLOSKI_LIVE_AGENT_PORT (19090), GLOSKI_LIVE_SSH_PORT (2222),
# GLOSKI_LOG_LEVEL (debug).
set -eu

root="$(cd "$(dirname "$0")/.." && pwd)"
dir="${GLOSKI_LIVE_DIR:-/tmp/gloski-live}"
port="${GLOSKI_LIVE_PORT:-18080}"
agent_port="${GLOSKI_LIVE_AGENT_PORT:-19090}"
ssh_port="${GLOSKI_LIVE_SSH_PORT:-2222}"
base="http://127.0.0.1:$port"

say() { printf 'live: %s\n' "$*"; }
die() {
	printf 'live: %s\n' "$*" >&2
	exit 1
}

running() { [ -f "$dir/$1.pid" ] && kill -0 "$(cat "$dir/$1.pid")" 2>/dev/null; }

# stop <name>: stop one process started by this script, by its saved PID.
stop() {
	if running "$1"; then
		pid="$(cat "$dir/$1.pid")"
		kill "$pid" 2>/dev/null || true
		for _ in 1 2 3 4 5 6 7 8 9 10; do
			kill -0 "$pid" 2>/dev/null || break
			sleep 0.3
		done
		kill -9 "$pid" 2>/dev/null || true
	fi
	rm -f "$dir/$1.pid"
}

devices() { curl -fsS "$base/api/devices" 2>/dev/null; }

# wait_for <text> <seconds>: wait until the device list contains the text.
wait_for() {
	tries=$(($2 * 2))
	while [ "$tries" -gt 0 ]; do
		if devices | grep -q "$1"; then
			return 0
		fi
		tries=$((tries - 1))
		sleep 0.5
	done
	return 1
}

up() {
	[ -x "$root/bin/gloski" ] || die "bin/gloski is missing; run 'make build' first."
	if running master; then
		say "the master is already running"
		status
		return
	fi
	if [ -n "$(find "$root/server" -name '*.go' -newer "$root/bin/gloski" 2>/dev/null | head -1)" ]; then
		say "WARNING: Go files changed after bin/gloski was built; run 'make build' to test the current code."
	fi
	mkdir -p "$dir/data"
	# A key for deploying to the test SSH server. Tailscale SSH needs none, but
	# this machine may not have Tailscale.
	if [ ! -f "$dir/id_ed25519" ] && command -v ssh-keygen >/dev/null 2>&1; then
		ssh-keygen -q -t ed25519 -N '' -f "$dir/id_ed25519"
	fi
	web_dir=""
	[ -f "$root/web/dist/index.html" ] && web_dir="$root/web/dist"

	GLOSKI_DATA_DIR="$dir/data" GLOSKI_PORT="$port" \
		GLOSKI_MASTER_AGENT_GRPC_HOST=127.0.0.1 GLOSKI_MASTER_AGENT_GRPC_PORT="$agent_port" \
		GLOSKI_MASTER_SSH_KEY_FILE="$dir/id_ed25519" GLOSKI_MASTER_WEB_DIR="$web_dir" \
		GLOSKI_LOG_LEVEL="${GLOSKI_LOG_LEVEL:-debug}" \
		nohup "$root/bin/gloski" >"$dir/master.log" 2>&1 &
	echo $! >"$dir/master.pid"

	if ! wait_for '"status":"online"' 20; then
		say "the master did not come up with an online device. Its log:"
		tail -20 "$dir/master.log" >&2
		stop master
		exit 1
	fi
	status
}

agent() {
	name="${1:-}"
	[ -n "$name" ] || die "usage: $0 agent <name>"
	running master || die "the master is not running; run '$0 up' first."
	running "agent-$name" && die "agent $name is already running."
	say "building the agent from the current source"
	(cd "$root/server" && CGO_ENABLED=0 go build -o "$dir/gloski-agent" ./cmd/gloski-agent)
	mkdir -p "$dir/agent-$name"
	GLOSKI_DATA_DIR="$dir/agent-$name" GLOSKI_AGENT_NAME="$name" \
		GLOSKI_AGENT_MASTER_URL="http://127.0.0.1:$agent_port" \
		GLOSKI_AGENT_JOIN_TOKEN="$(cat "$dir/data/master-join-token")" \
		GLOSKI_LOG_LEVEL="${GLOSKI_LOG_LEVEL:-debug}" \
		nohup "$dir/gloski-agent" >"$dir/agent-$name.log" 2>&1 &
	echo $! >"$dir/agent-$name.pid"
	if ! wait_for "\"name\":\"$name\"" 15; then
		say "agent $name did not register. Its log:"
		tail -20 "$dir/agent-$name.log" >&2
		exit 1
	fi
	say "agent $name is connected (log: $dir/agent-$name.log)"
}

sshd() {
	running sshd && die "the test SSH server is already running."
	mkdir -p "$dir"
	(cd "$root/server" && go build -o "$dir/sshd" ./internal/provisioning/sshtest/sshd)
	nohup "$dir/sshd" -addr "127.0.0.1:$ssh_port" >"$dir/sshd.log" 2>&1 &
	echo $! >"$dir/sshd.pid"
	sleep 1
	running sshd || die "the test SSH server did not start: $(cat "$dir/sshd.log")"
	say "test SSH server on 127.0.0.1:$ssh_port (it runs commands as you, on this machine)"
	say "deploy to it:"
	say "  curl -X POST -H 'Content-Type: application/json' $base/api/devices/deploy \\"
	say "    -d '{\"name\":\"ssh-test\",\"host\":\"127.0.0.1\",\"user\":\"$(id -un)\",\"ssh_port\":$ssh_port}'"
	touch "$dir/sshd-used"
	say "the agent is installed under /tmp/gloski; '$0 down' stops and removes it."
}

status() {
	if ! running master; then
		say "the master is not running"
		return 1
	fi
	say "dashboard and API: $base"
	say "agent port:        127.0.0.1:$agent_port"
	say "master log:        $dir/master.log"
	say "data directory:    $dir/data"
	say "all logs by trace: curl '$base/api/logs?trace=<X-Request-ID>'"
	say "devices:"
	devices | tr '{' '\n' | sed -n 's/.*"id":"\([^"]*\)".*"name":"\([^"]*\)".*"hostname".*"status":"\([^"]*\)".*/    \1  \2  \3/p'
}

down() {
	[ -d "$dir" ] || {
		say "nothing to stop"
		return
	}
	for pidfile in "$dir"/agent-*.pid; do
		[ -f "$pidfile" ] && stop "$(basename "$pidfile" .pid)"
	done
	stop sshd
	stop master
	# An agent deployed through the test SSH server lives outside the scratch
	# directory; the master is gone, so nothing would restart or remove it.
	if [ -f "$dir/sshd-used" ] && [ -d /tmp/gloski ]; then
		[ -f /tmp/gloski/agent.pid ] && kill "$(cat /tmp/gloski/agent.pid)" 2>/dev/null || true
		rm -rf /tmp/gloski
	fi
	rm -rf "$dir"
	say "stopped; removed $dir"
}

case "${1:-}" in
up) up ;;
agent) agent "${2:-}" ;;
sshd) sshd ;;
status) status ;;
down) down ;;
*)
	sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac
