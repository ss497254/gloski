package agent

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/proto/agentv1"
)

func TestProcessStartTimeMatchesSelf(t *testing.T) {
	pid := os.Getpid()
	start, ok := processStartTime(pid)
	if !ok || start == 0 {
		t.Fatalf("processStartTime(%d) = (%d, %v), want non-zero true", pid, start, ok)
	}
	if !processAlive(pid, start) {
		t.Fatalf("processAlive(%d, %d) = false, want true", pid, start)
	}
	if processAlive(pid, start+1) {
		t.Fatalf("processAlive with mismatched starttime = true, want false")
	}
}

func TestDetachedJobSurvivesAndIsAdopted(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Mode:  config.ModeAgent,
		Shell: "/bin/sh",
	}

	w := &Runtime{
		cfg:        cfg,
		jobs:       make(map[string]*job),
		terms:      make(map[string]*PTYSession),
		serviceDir: dir,
	}

	w.startJob(context.Background(), "svc-1", &agentv1.RunJob{
		Command: "echo hello-service; sleep 30",
		Detach:  true,
	})

	var pid int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(dir, "svc-1", "meta.json")); err == nil {
			w.mu.Lock()
			j := w.jobs["svc-1"]
			w.mu.Unlock()
			if j != nil {
				j.mu.Lock()
				jpid := j.pid
				nchunks := len(j.chunks)
				j.mu.Unlock()
				if jpid > 0 && nchunks > 0 {
					pid = jpid
					break
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("detached service did not start and log within 3s")
	}

	// Simulate agent shutdown: stopJobs must NOT kill detached services.
	w.stopJobs()
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("detached service pid %d died on stopJobs: %v", pid, err)
	}

	// Simulate new agent process adopting the running service from disk.
	w2 := &Runtime{
		cfg:        cfg,
		jobs:       make(map[string]*job),
		terms:      make(map[string]*PTYSession),
		serviceDir: dir,
	}
	w2.scanDetachedJobs()
	t.Cleanup(func() {
		w2.cancelJob("svc-1")
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	})

	states := w2.jobStates()
	if len(states) != 1 || states[0].Id != "svc-1" || !states[0].Detached || states[0].Finished || states[0].Pid != int32(pid) {
		t.Fatalf("unexpected adopted jobStates: %+v", states)
	}

	// Cancel stops it cleanly.
	w2.cancelJob("svc-1")
	waitDead := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDead) {
		if !processAlive(pid, 0) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	t.Fatalf("detached service pid %d did not stop after cancelJob", pid)
}

func TestDisconnectGraceStopsConfiguredJob(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		Mode:  config.ModeAgent,
		Shell: "/bin/sh",
	}

	w := &Runtime{
		cfg:        cfg,
		jobs:       make(map[string]*job),
		terms:      make(map[string]*PTYSession),
		serviceDir: dir,
	}
	w.setDisconnectPolicy("stop_after_grace", 1)

	w.startJob(context.Background(), "svc-grace", &agentv1.RunJob{
		Command:            "sleep 30",
		Detach:             true,
		OnDisconnect:       "stop_after_grace",
		DisconnectGraceSec: 1,
	})

	var pid int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		j := w.jobs["svc-grace"]
		w.mu.Unlock()
		if j != nil {
			j.mu.Lock()
			jpid := j.pid
			j.mu.Unlock()
			if jpid > 0 {
				pid = jpid
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("service did not start")
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	w.scheduleDisconnectStop()
	waitDead := time.Now().Add(4 * time.Second)
	for time.Now().Before(waitDead) {
		if !processAlive(pid, 0) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("service pid %d was not stopped after disconnect grace", pid)
}

func TestScanDetachedJobsSweepsGarbageAndStopAllJobsCleansUp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "services")
	if err := os.MkdirAll(filepath.Join(dir, "broken-empty"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "broken-json"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "broken-json", "meta.json"), []byte("{not-json"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stray.tmp"), []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}

	w := &Runtime{
		cfg:        &config.Config{Mode: config.ModeAgent, Shell: "/bin/sh"},
		jobs:       make(map[string]*job),
		terms:      make(map[string]*PTYSession),
		serviceDir: dir,
	}
	w.scanDetachedJobs()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected empty services dir %s to be pruned, stat err = %v", dir, err)
	}

	// Now start a detached job, stopAllJobs, and removeAllServiceDirs.
	w.startJob(context.Background(), "svc-clean", &agentv1.RunJob{
		Command: "sleep 30",
		Detach:  true,
	})
	var pid int
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		j := w.jobs["svc-clean"]
		w.mu.Unlock()
		if j != nil {
			j.mu.Lock()
			pid = j.pid
			j.mu.Unlock()
			if pid > 0 {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("service did not start")
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	w.stopAllJobs()
	w.removeAllServiceDirs()
	if processAlive(pid, 0) {
		t.Fatalf("detached pid %d still alive after stopAllJobs", pid)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("services dir %s still exists after removeAllServiceDirs: %v", dir, err)
	}
}
