package provisioning

import (
	"context"
	"strings"

	"github.com/ss497254/gloski/internal/agentdist"
)

// AgentState is what a read-only probe of a device's install directory found.
// A false value means "not there" or "not usable", never "the device is bad".
type AgentState struct {
	Dir      bool
	Binary   bool
	Runnable bool
	Running  bool
	PID      string
}

// Probe connects over SSH and inspects the agent install directory. It does
// not change anything on the device, so it is safe to run at any time.
func (i *Installer) Probe(ctx context.Context, target Target) (AgentState, error) {
	if err := target.ValidateSSH(); err != nil {
		return AgentState{}, err
	}
	output, err := i.runCommand(ctx, target, "sh -s", strings.NewReader(probeScript(target.RemoteBase)))
	if err != nil {
		return AgentState{}, err
	}
	return AgentState{
		Dir:      field(output, "GLOSKI_PROBE", "dir") == "yes",
		Binary:   field(output, "GLOSKI_PROBE", "binary") == "yes",
		Runnable: field(output, "GLOSKI_PROBE", "runnable") == "yes",
		Running:  field(output, "GLOSKI_PROBE", "running") == "yes",
		PID:      field(output, "GLOSKI_PROBE", "pid"),
	}, nil
}

// probeScript reports only facts. The version check is what catches a noexec
// mount, which "test -x" cannot see.
func probeScript(dir string) string {
	return `set -u
DIR=` + agentdist.Quote(dir) + `
if [ -d "$DIR" ]; then echo "GLOSKI_PROBE dir=yes"; else echo "GLOSKI_PROBE dir=no"; fi
if [ -x "$DIR/gloski-agent" ]; then echo "GLOSKI_PROBE binary=yes"; else echo "GLOSKI_PROBE binary=no"; fi
RUNNABLE=no
if [ -x "$DIR/gloski-agent" ]; then
  if command -v timeout >/dev/null 2>&1; then
    timeout 5 "$DIR/gloski-agent" -v >/dev/null 2>&1 && RUNNABLE=yes
  else
    "$DIR/gloski-agent" -v >/dev/null 2>&1 && RUNNABLE=yes
  fi
fi
echo "GLOSKI_PROBE runnable=$RUNNABLE"
pid=$(cat "$DIR/agent.pid" 2>/dev/null || true)
if [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null; then
  echo "GLOSKI_PROBE running=yes pid=$pid"
else
  echo "GLOSKI_PROBE running=no"
fi
`
}

// AccessState is what the master can do on a device over SSH: how it logged
// in, as which user, and whether that user can write the install directory.
type AccessState struct {
	// Auth is the method the device accepted: AuthNone, "ssh-agent key" or
	// "key <path>".
	Auth string
	User string
	Root bool
	// Dir is the install directory, or its nearest existing parent when it
	// does not exist yet; DirWritable says whether a file could be created in it.
	Dir         string
	DirWritable bool
}

// Access logs in over SSH and checks the user and the install directory. The
// only write is a probe file that is removed at once; nothing else changes.
func (i *Installer) Access(ctx context.Context, target Target) (AccessState, error) {
	if err := target.ValidateSSH(); err != nil {
		return AccessState{}, err
	}
	client, auth, err := i.connectAuth(ctx, target)
	if err != nil {
		return AccessState{}, err
	}
	defer client.Close()
	output, err := i.runCommandOn(client, "sh -s", strings.NewReader(accessScript(target.RemoteBase)))
	if err != nil {
		return AccessState{Auth: auth}, err
	}
	return AccessState{
		Auth:        auth,
		User:        field(output, "GLOSKI_ACCESS", "user"),
		Root:        field(output, "GLOSKI_ACCESS", "uid") == "0",
		Dir:         field(output, "GLOSKI_ACCESS", "dir"),
		DirWritable: field(output, "GLOSKI_ACCESS", "writable") == "yes",
	}, nil
}

// accessScript walks up to the nearest existing directory, because a first
// install creates the install directory itself.
func accessScript(dir string) string {
	return `set -u
DIR=` + agentdist.Quote(dir) + `
echo "GLOSKI_ACCESS uid=$(id -u) user=$(id -un 2>/dev/null || echo unknown)"
d="$DIR"
while [ ! -d "$d" ] && [ "$d" != "/" ]; do d=$(dirname "$d"); done
probe="$d/.gloski-access-$$"
if ( : > "$probe" ) 2>/dev/null; then rm -f "$probe"; w=yes; else w=no; fi
echo "GLOSKI_ACCESS dir=$d writable=$w"
`
}
