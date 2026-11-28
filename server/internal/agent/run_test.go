package agent

import (
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/proto/agentv1"
)

type fakeAgentStream struct {
	agentv1.Agent_ConnectClient
	sent chan *agentv1.AgentMessage
}

func (f *fakeAgentStream) Send(msg *agentv1.AgentMessage) error {
	f.sent <- msg
	return nil
}

func (f *fakeAgentStream) CloseSend() error { return nil }

func TestHeartbeatLoopDynamicStatsStream(t *testing.T) {
	store := system.NewStore(10)
	store.Push(&system.Stats{Hostname: "test-host"})

	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 16)}
	rateCh := make(chan int, 1)
	w := &Runtime{
		stats:       system.NewService(store, nil),
		stream:      stream,
		statsRateCh: rateCh,
	}

	done := make(chan struct{})
	finished := make(chan struct{})
	go w.heartbeatLoop(done, 60, rateCh, func() { close(finished) })
	defer func() {
		close(done)
		<-finished
	}()

	// Speeding up via StatsStreamControl immediately emits one heartbeat,
	// then keeps ticking at the faster 1s interval.
	w.handle(&agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_StatsStream{
			StatsStream: &agentv1.StatsStreamControl{IntervalSec: 1},
		},
	})
	select {
	case msg := <-stream.sent:
		if msg.GetHeartbeat() == nil || msg.GetHeartbeat().GetStatsJson() == "" {
			t.Fatalf("expected immediate heartbeat, got %+v", msg)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatal("timed out waiting for immediate heartbeat on speed-up")
	}

	select {
	case msg := <-stream.sent:
		if msg.GetHeartbeat() == nil {
			t.Fatalf("expected 1s tick heartbeat, got %+v", msg)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("timed out waiting for 1s live stats heartbeat")
	}

	// Returning to 0 restores baseInterval (60s): no heartbeat arrives within 1.2s.
	w.handle(&agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_StatsStream{
			StatsStream: &agentv1.StatsStreamControl{IntervalSec: 0},
		},
	})
	// Drain any heartbeat that raced with the reset.
	for len(stream.sent) > 0 {
		<-stream.sent
	}
	select {
	case msg := <-stream.sent:
		t.Fatalf("unexpected heartbeat after returning to 60s idle cadence: %+v", msg)
	case <-time.After(1200 * time.Millisecond):
	}
}

func TestRunJobTimeoutAndEnv(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 32)}
	w := &Runtime{
		cfg:    &config.Config{Shell: "/bin/sh"},
		stream: stream,
		jobs:   make(map[string]*job),
	}

	// Env variables are passed cleanly without shell interpolation.
	w.startJob("job-env", &agentv1.RunJob{
		Command: `printf '%s' "$GLOSKI_PARAM_MSG"`,
		Env:     map[string]string{"GLOSKI_PARAM_MSG": "hello;world"},
	})
	var gotOut string
	var gotRes *agentv1.JobResult
	deadline := time.After(3 * time.Second)
	for gotRes == nil {
		select {
		case msg := <-stream.sent:
			if out := msg.GetJobOutput(); out != nil {
				gotOut += string(out.GetChunk())
			}
			if res := msg.GetJobResult(); res != nil {
				gotRes = res
			}
		case <-deadline:
			t.Fatal("timed out waiting for env job")
		}
	}
	if gotOut != "hello;world" || gotRes.GetExitCode() != 0 {
		t.Fatalf("env job output=%q result=%+v", gotOut, gotRes)
	}

	// Timeout kills long-running task and reports timeout error.
	w.startJob("job-timeout", &agentv1.RunJob{
		Command:    "sleep 10",
		TimeoutSec: 1,
	})
	var timeoutRes *agentv1.JobResult
	deadline = time.After(4 * time.Second)
	for timeoutRes == nil {
		select {
		case msg := <-stream.sent:
			if msg.GetRequestId() == "job-timeout" {
				if res := msg.GetJobResult(); res != nil {
					timeoutRes = res
				}
			}
		case <-deadline:
			t.Fatal("timed out waiting for job timeout")
		}
	}
	if timeoutRes.GetExitCode() != -1 || timeoutRes.GetError() != "timed out after 1s" {
		t.Fatalf("unexpected timeout result: %+v", timeoutRes)
	}
}
