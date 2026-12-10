package agent

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/proto/agentv1"
)

func newLifetimeRuntime(masterURL string) (*Runtime, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := &config.Config{Shell: "/bin/sh"}
	cfg.Agent.MasterURL = masterURL
	w := &Runtime{
		cfg:       cfg,
		name:      "test",
		shutdown:  cancel,
		jobs:      make(map[string]*job),
		terminals: make(map[string]*PTYSession),
	}
	return w, ctx
}

// An agent that cannot reach the master past the grace period stops its jobs
// and returns, even though it never registered once.
func TestRunExitsAfterGraceAndStopsJobs(t *testing.T) {
	// Port 1 on loopback refuses connections, so the master is unreachable.
	w, ctx := newLifetimeRuntime("http://127.0.0.1:1")
	w.masterGrace.Store(int64(300 * time.Millisecond))

	w.startJob(context.Background(), "job-1", &agentv1.RunJob{Command: "sleep 30"})
	w.mu.Lock()
	j := w.jobs["job-1"]
	w.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	pid := 0
	for pid == 0 && time.Now().Before(deadline) {
		j.mu.Lock()
		pid = j.pid
		j.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if pid == 0 {
		t.Fatal("job never started")
	}

	result := make(chan error, 1)
	go func() { result <- w.run(ctx) }()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "master unreachable") {
			t.Fatalf("run returned %v, want a master unreachable error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("agent did not exit after the grace period")
	}

	select {
	case <-j.done:
	default:
		t.Fatal("job was still running when run returned")
	}
	// The leader is reaped by the time the job is done, but other members of
	// its group are reaped by init a moment later; give them that moment.
	gone := time.Now().Add(3 * time.Second)
	for syscall.Kill(-pid, 0) == nil {
		if time.Now().After(gone) {
			t.Fatalf("job process group %d is still alive", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// While connected the grace clock is stopped, however short the grace.
func TestGraceDoesNotRunWhileConnected(t *testing.T) {
	w, ctx := newLifetimeRuntime("")
	defer w.shutdown()
	w.masterGrace.Store(int64(50 * time.Millisecond))
	w.masterReached()
	go w.watchMaster(ctx)
	time.Sleep(300 * time.Millisecond)
	if w.graceExpired.Load() || ctx.Err() != nil {
		t.Fatal("grace expired while the master was reachable")
	}

	// Losing the master starts the clock; a failed reconnect does not reset it.
	w.masterLost()
	w.lostMu.Lock()
	first := w.lostSince
	w.lostMu.Unlock()
	w.masterLost()
	w.lostMu.Lock()
	second := w.lostSince
	w.lostMu.Unlock()
	if !first.Equal(second) {
		t.Fatal("a second masterLost moved the start of the grace clock")
	}
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("grace did not expire after the master was lost")
	}
	if !w.graceExpired.Load() {
		t.Fatal("graceExpired not set")
	}
}

func TestPolicyUpdateSetsMasterGrace(t *testing.T) {
	w, _ := newLifetimeRuntime("")
	if got := w.currentMasterGrace(); got != defaultMasterGrace {
		t.Fatalf("default grace = %s, want %s", got, defaultMasterGrace)
	}
	w.handle(&agentv1.MasterMessage{Payload: &agentv1.MasterMessage_PolicyUpdate{
		PolicyUpdate: &agentv1.PolicyUpdate{MasterGraceSec: 90},
	}})
	if got := w.currentMasterGrace(); got != 90*time.Second {
		t.Fatalf("grace after update = %s, want 90s", got)
	}
	// Zero means "no value", not "exit at once".
	w.handle(&agentv1.MasterMessage{Payload: &agentv1.MasterMessage_PolicyUpdate{
		PolicyUpdate: &agentv1.PolicyUpdate{},
	}})
	if got := w.currentMasterGrace(); got != 90*time.Second {
		t.Fatalf("grace after empty update = %s, want 90s", got)
	}
}

// stopEverything also closes terminals.
func TestStopEverythingClosesTerminals(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w, _ := newLifetimeRuntime("")
	w.stream = stream
	w.openTerminal("term-1", &agentv1.TerminalOpen{})
	w.mu.Lock()
	session := w.terminals["term-1"]
	w.mu.Unlock()
	if session == nil {
		t.Fatal("terminal did not open")
	}
	pid := session.cmd.Process.Pid
	w.stopEverything()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The shell may linger as a zombie until its waiter reaps it.
	if state, _, ok := procState(pid); ok && state != 'Z' && state != 'X' {
		t.Fatalf("terminal shell %d still running (state %c)", pid, state)
	}
	w.mu.Lock()
	left := len(w.terminals)
	w.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d terminal(s) left after stopEverything", left)
	}
}

// procState reads a process's state letter from /proc.
func procState(pid int) (byte, string, bool) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, "", false
	}
	text := string(raw)
	idx := strings.LastIndexByte(text, ')')
	if idx < 0 || idx+2 >= len(text) {
		return 0, "", false
	}
	return text[idx+2], text, true
}
