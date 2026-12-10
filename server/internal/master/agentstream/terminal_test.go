package agentstream

import (
	"testing"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestReplayGoesOnlyToTheNewViewer(t *testing.T) {
	subs := newTerminalSubscribers()
	existing := newTerminalOutput()
	newcomer := newTerminalOutput()
	subs.add(existing)
	subs.add(newcomer)
	conn := &connection{
		terminals:   map[string]*terminalSubscribers{"s1": subs},
		replayViews: map[string]*TerminalOutput{"token": newcomer},
	}

	conn.terminalOutput("s1", &agentv1.TerminalOutput{Data: []byte("replayed"), ReplayFor: "token"})
	chunk, ok := newcomer.Next(make(chan struct{}))
	if !ok || string(chunk) != "replayed" {
		t.Fatalf("new viewer received %q, ok=%v", chunk, ok)
	}
	stopped := make(chan struct{})
	close(stopped)
	if _, ok := existing.Next(stopped); ok {
		t.Fatal("existing viewer received another browser's replay")
	}
	if len(conn.replayViews) != 0 {
		t.Fatal("replay token was not consumed")
	}
}

func TestTerminalSubscribersShareOutput(t *testing.T) {
	subs := newTerminalSubscribers()
	first := newTerminalOutput()
	second := newTerminalOutput()
	subs.add(first)
	subs.add(second)

	subs.push([]byte("shared output"))
	for name, output := range map[string]*TerminalOutput{"first": first, "second": second} {
		chunk, ok := output.Next(make(chan struct{}))
		if !ok || string(chunk) != "shared output" {
			t.Fatalf("%s received %q, ok=%v", name, chunk, ok)
		}
	}

	// Closing one browser must not end the other's view.
	subs.remove(first)
	stop := make(chan struct{})
	close(stop)
	if _, ok := first.Next(stop); ok {
		t.Fatal("removed viewer should be closed")
	}
	subs.push([]byte("still running"))
	chunk, ok := second.Next(make(chan struct{}))
	if !ok || string(chunk) != "still running" {
		t.Fatalf("remaining viewer received %q, ok=%v", chunk, ok)
	}

	subs.close()
	if _, ok := second.Next(stop); ok {
		t.Fatal("explicit close must end every viewer")
	}
}
