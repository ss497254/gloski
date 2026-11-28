package master

import (
	"context"
	"testing"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestTerminalReattachTransport(t *testing.T) {
	tower := newRoutesTower(t)
	_, stream, deviceID := connectFakeHostToolAgent(t, tower, "reattach-node")

	requests := make(chan *agentv1.MasterMessage, 8)
	go func() {
		for {
			msg, err := stream.Recv()
			if err != nil {
				return
			}
			if msg.GetTerminalList() != nil {
				_ = stream.Send(&agentv1.AgentMessage{
					RequestId: msg.GetRequestId(),
					Payload: &agentv1.AgentMessage_TerminalListResult{
						TerminalListResult: &agentv1.TerminalListResult{
							Json: `[{"id":"sess-1","cwd":"/tmp","started_at":"2026-11-28T00:00:00Z","detached_at":"2026-11-28T00:01:00Z"}]`,
						},
					},
				})
				continue
			}
			requests <- msg
		}
	}()

	info, err := tower.agentService.ListTerminals(context.Background(), deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if len(info) != 1 || info[0].ID != "sess-1" || info[0].DetachedAt == "" {
		t.Fatalf("unexpected terminal list: %+v", info)
	}

	if _, _, err := tower.agentService.OpenTerminal(deviceID, "", 80, 24, "sess-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-requests:
		open := msg.GetTerminalOpen()
		if open == nil || open.GetSessionId() != "sess-1" {
			t.Fatalf("expected reattach with session id, got %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("terminal open was not sent")
	}

	if err := tower.agentService.DetachTerminal(deviceID, "sess-1"); err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-requests:
		if msg.GetTerminalDetach() == nil {
			t.Fatalf("expected terminal detach, got %+v", msg)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("terminal detach was not sent")
	}
}
