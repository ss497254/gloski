package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestTerminalReattachAfterDetach(t *testing.T) {
	t.Setenv("SHELL", "/bin/sh")
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{
		stream: stream,
		terms:  make(map[string]*PTYSession),
	}

	w.openTerminal("sess-1", &agentv1.TerminalOpen{Cols: 80, Rows: 24})
	defer w.closeTerminal("sess-1")
	if _, ok := w.terms["sess-1"]; !ok {
		t.Fatal("terminal session was not registered")
	}

	w.terminalInput("sess-1", []byte("echo gloski-reattach\n"))
	if !waitForTerminalData(t, stream, "gloski-reattach") {
		t.Fatal("did not see live terminal output before detaching")
	}

	w.terminalDetach("sess-1")
	session := w.terms["sess-1"]
	if session == nil || !session.isDetached() {
		t.Fatal("session should be detached but still alive")
	}
	if _, ok := w.terms["sess-1"]; !ok {
		t.Fatal("detach must not remove the PTY")
	}

	// A different request id reattaches to the same stable session id.
	w.openTerminal("reattach-req", &agentv1.TerminalOpen{SessionId: "sess-1", Cols: 100, Rows: 30})
	if !waitForTerminalData(t, stream, "gloski-reattach") {
		t.Fatal("reattach did not replay the buffered output")
	}
	if w.terms["sess-1"].isDetached() {
		t.Fatal("reattached session must no longer be detached")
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

func TestTerminalReplayBufferIsBounded(t *testing.T) {
	session := &PTYSession{}
	chunk := make([]byte, 32*1024)
	for i := 0; i < 8; i++ {
		session.remember(chunk)
	}
	if len(session.buffer) > terminalReplayBytes {
		t.Fatalf("replay buffer = %d, cap = %d", len(session.buffer), terminalReplayBytes)
	}
}
