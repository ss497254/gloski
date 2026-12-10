package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestTerminalReattachKeepsShellAndTitle(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{
		stream:    stream,
		terminals: make(map[string]*PTYSession),
	}

	w.openTerminal("sess-1", &agentv1.TerminalOpen{Cols: 80, Rows: 24, Title: "Build"})
	defer w.closeTerminal("sess-1")

	w.terminalInput("sess-1", []byte("echo gloski-reattach\n"))
	if !waitForTerminalData(t, stream, "gloski-reattach") {
		t.Fatal("did not see live terminal output")
	}

	// A second browser attaches to the same session with a different request id.
	w.openTerminal("reattach-req", &agentv1.TerminalOpen{SessionId: "sess-1", Cols: 100, Rows: 30, Title: "Build"})
	if !waitForTerminalData(t, stream, "gloski-reattach") {
		t.Fatal("reattach did not replay the buffered output")
	}
	session := w.terminals["sess-1"]
	if session == nil {
		t.Fatal("reattach must not replace the PTY")
	}
	if session.title != "Build" {
		t.Fatalf("title = %q, want Build", session.title)
	}

	w.handleTerminalList("list-req")
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-stream.sent:
			result := msg.GetTerminalListResult()
			if result == nil || msg.GetRequestId() != "list-req" {
				continue
			}
			if !strings.Contains(result.GetJson(), `"title":"Build"`) {
				t.Fatalf("terminal list missing shared title: %s", result.GetJson())
			}
			return
		case <-deadline:
			t.Fatal("terminal list was not sent")
		}
	}
}

func waitForTerminalData(t *testing.T, stream *fakeAgentStream, want string) bool {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-stream.sent:
			out := msg.GetTerminalOutput()
			if out != nil && !out.GetClosed() && strings.Contains(string(out.GetData()), want) {
				return true
			}
		case <-deadline:
			return false
		}
	}
}

func TestTerminalSurvivesStreamSendFailure(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{stream: stream, terminals: make(map[string]*PTYSession)}
	w.openTerminal("s1", &agentv1.TerminalOpen{Cols: 80, Rows: 24})
	defer w.closeTerminal("s1")

	w.terminalInput("s1", []byte("echo BEFORE-DISCONNECT\n"))
	if !waitForTerminalData(t, stream, "BEFORE-DISCONNECT") {
		t.Fatal("no output before disconnect")
	}

	w.sendMu.Lock()
	w.stream = nil
	w.sendMu.Unlock()
	w.terminalInput("s1", []byte("echo WHILE-DISCONNECTED\n"))
	time.Sleep(200 * time.Millisecond)
	if w.terminals["s1"] == nil {
		t.Fatal("a failed send killed the PTY")
	}

	w.sendMu.Lock()
	w.stream = stream
	w.sendMu.Unlock()
	w.openTerminal("attach", &agentv1.TerminalOpen{SessionId: "s1", Cols: 80, Rows: 24})
	if !waitForTerminalData(t, stream, "WHILE-DISCONNECTED") {
		t.Fatal("output produced during the outage was not replayed")
	}
}

// BenchmarkTerminalRemember measures replay retention at flood rates: the
// ring must overwrite in place, not memmove the whole buffer per read.
func BenchmarkTerminalRemember(b *testing.B) {
	session := &PTYSession{}
	chunk := make([]byte, 16*1024)
	b.SetBytes(int64(len(chunk)))
	for i := 0; i < b.N; i++ {
		session.remember(chunk)
	}
}

func TestTerminalReplayBufferIsBounded(t *testing.T) {
	session := &PTYSession{}
	chunk := make([]byte, 32*1024)
	for i := range chunk {
		chunk[i] = byte(i % 251)
	}
	for i := 0; i < 8; i++ {
		session.remember(chunk)
	}
	replay := session.replayBytes()
	if len(replay) > terminalReplayBytes {
		t.Fatalf("replay buffer = %d, cap = %d", len(replay), terminalReplayBytes)
	}
	// The ring keeps the newest bytes, in order, across wraps.
	if len(replay) != terminalReplayBytes || replay[0] != chunk[0] || replay[len(replay)-1] != chunk[len(chunk)-1] {
		t.Fatalf("replay tail mismatch: len=%d first=%d last=%d", len(replay), replay[0], replay[len(replay)-1])
	}
	// A chunk bigger than the ring keeps only its own tail.
	big := make([]byte, terminalReplayBytes+10)
	for i := range big {
		big[i] = byte(i % 253)
	}
	session.remember(big)
	replay = session.replayBytes()
	if len(replay) != terminalReplayBytes || replay[0] != big[10] {
		t.Fatalf("oversize chunk: len=%d first=%d want %d", len(replay), replay[0], big[10])
	}
}
