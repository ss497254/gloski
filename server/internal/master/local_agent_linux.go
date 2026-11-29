//go:build linux

package master

import (
	"os/exec"
	"syscall"
)

// setParentDeathSignal makes the kernel kill the local agent if the master
// dies without a chance to shut it down (SIGKILL, OOM). A clean shutdown still
// ends it through supervise.
func setParentDeathSignal(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
