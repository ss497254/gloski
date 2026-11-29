//go:build !linux

package master

import "os/exec"

// setParentDeathSignal is Linux-only. Elsewhere the pid file and leftover
// cleanup still cover an unclean master exit.
func setParentDeathSignal(command *exec.Cmd) {}
