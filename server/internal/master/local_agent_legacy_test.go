package master

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A service left running by a protocol 1 local agent is stopped once, so the
// reconciler does not run a second copy beside it.
func TestStopLegacyServicesStopsRecordedProcess(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()

	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	fields := strings.Fields(text[strings.LastIndexByte(text, ')')+2:])
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	root := filepath.Join(t.TempDir(), "services")
	if err := os.MkdirAll(filepath.Join(root, "svc-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"id":"svc-1","pid":%d,"start_time":%d}`, pid, start)
	if err := os.WriteFile(filepath.Join(root, "svc-1", "meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	// A record whose start time does not match is someone else's process.
	if err := os.MkdirAll(filepath.Join(root, "svc-2"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := fmt.Sprintf(`{"id":"svc-2","pid":%d,"start_time":%d}`, os.Getpid(), 1)
	if err := os.WriteFile(filepath.Join(root, "svc-2", "meta.json"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}

	stopLegacyServices(root)
	select {
	case <-exited:
	case <-time.After(3 * time.Second):
		t.Fatalf("legacy service pid %d was not stopped", pid)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("legacy service directory left behind: %v", err)
	}
}
