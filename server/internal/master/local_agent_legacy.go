package master

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/logger"
)

// stopLegacyServices stops services a protocol 1 local agent started detached
// under root, so they outlived it. Agents no longer do that; without this the
// reconciler would start a second copy beside each one. Remote devices get the
// same sweep from the install script.
func stopLegacyServices(root string) {
	metas, _ := filepath.Glob(filepath.Join(root, "*", "meta.json"))
	for _, path := range metas {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var meta struct {
			PID       int    `json:"pid"`
			StartTime uint64 `json:"start_time"`
		}
		if json.Unmarshal(raw, &meta) != nil || meta.PID <= 1 || !sameProcess(meta.PID, meta.StartTime) {
			continue
		}
		logger.Info("local agent: stopping service pid=%d left by an older agent", meta.PID)
		_ = syscall.Kill(-meta.PID, syscall.SIGTERM)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && sameProcess(meta.PID, meta.StartTime) {
			time.Sleep(100 * time.Millisecond)
		}
		_ = syscall.Kill(-meta.PID, syscall.SIGKILL)
	}
	if _, err := os.Stat(root); err == nil {
		_ = os.RemoveAll(root)
	}
}

// sameProcess reports whether pid is still the process that started at
// startTime (clock ticks, field 22 of /proc/<pid>/stat), so a reused pid is
// never signalled.
func sameProcess(pid int, startTime uint64) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	text := string(raw)
	idx := strings.LastIndexByte(text, ')')
	if idx < 0 || idx+2 >= len(text) {
		return false
	}
	fields := strings.Fields(text[idx+2:])
	if len(fields) <= 19 || fields[0] == "Z" || fields[0] == "X" {
		return false
	}
	actual, err := strconv.ParseUint(fields[19], 10, 64)
	return err == nil && startTime != 0 && actual == startTime
}
