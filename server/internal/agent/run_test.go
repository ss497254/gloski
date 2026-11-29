package agent

import (
	"context"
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

func TestNextReconnectBackoffStopsAtCap(t *testing.T) {
	for current, want := range map[time.Duration]time.Duration{
		0:                       time.Second,
		time.Second:             2 * time.Second,
		16 * time.Second:        30 * time.Second,
		maxReconnectBackoff:     30 * time.Second,
		2 * maxReconnectBackoff: 30 * time.Second,
	} {
		if got := nextReconnectBackoff(current); got != want {
			t.Errorf("nextReconnectBackoff(%s) = %s, want %s", current, got, want)
		}
	}
}

func TestHeartbeatLoopDynamicStatsStream(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 16)}
	rateCh := make(chan int, 1)
	w := &Runtime{
		stats:       system.NewService(system.NewCollector()),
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
	w.startJob(context.Background(), "job-env", &agentv1.RunJob{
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
	w.startJob(context.Background(), "job-timeout", &agentv1.RunJob{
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

func TestJobOutputIsGatheredIntoChunks(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{stream: stream}
	j := &job{id: "job-1"}
	stdout := &jobOutput{runtime: w, job: j}
	stderr := &jobOutput{runtime: w, job: j, stderr: true}

	for i := 0; i < 100; i++ {
		_, _ = stdout.Write([]byte("line\n"))
	}
	_, _ = stderr.Write([]byte("oops\n"))
	w.finishJob(j, 0, "")

	// 100 small writes become one chunk; the switch to stderr starts another,
	// and finishing sends both ahead of the result.
	first := (<-stream.sent).GetJobOutput()
	if first == nil || first.GetSeq() != 1 || first.GetStderr() || len(first.GetChunk()) != 500 {
		t.Fatalf("first chunk = %+v, want 500 stdout bytes with seq 1", first)
	}
	second := (<-stream.sent).GetJobOutput()
	if second == nil || second.GetSeq() != 2 || !second.GetStderr() || string(second.GetChunk()) != "oops\n" {
		t.Fatalf("second chunk = %+v, want the stderr line with seq 2", second)
	}
	if result := (<-stream.sent).GetJobResult(); result == nil {
		t.Fatal("expected the job result after its output")
	}

	// Output that does not fill a chunk still goes out after the delay.
	slow := &job{id: "job-2"}
	_, _ = (&jobOutput{runtime: w, job: slow}).Write([]byte("tick\n"))
	select {
	case msg := <-stream.sent:
		if string(msg.GetJobOutput().GetChunk()) != "tick\n" {
			t.Fatalf("delayed chunk = %+v", msg)
		}
	case <-time.After(10 * jobChunkDelay):
		t.Fatal("pending output was never sent")
	}
}

func TestLogBufferKeepsNewestAndShipsInOrder(t *testing.T) {
	buffer := &logBuffer{}
	for i := 0; i < logBufferLines+3; i++ {
		_, _ = buffer.Write([]byte{byte(i)})
	}
	// The three oldest lines made room for the newest.
	first := buffer.take(2)
	if len(first) != 2 || first[0][0] != 3 || first[1][0] != 4 {
		t.Fatalf("first batch = %v, want lines 3 and 4", first)
	}
	// A batch that could not be sent goes back in front, in order.
	buffer.putBack(first)
	if again := buffer.take(3); len(again) != 3 || again[0][0] != 3 || again[2][0] != 5 {
		t.Fatalf("after putBack = %v, want lines 3, 4, 5", again)
	}

	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{stream: stream, logs: &logBuffer{}}
	_, _ = w.logs.Write([]byte(`{"msg":"hello"}`))
	done := make(chan struct{})
	go w.shipLogs(done)
	defer close(done)
	select {
	case msg := <-stream.sent:
		if lines := msg.GetLogBatch().GetLines(); len(lines) != 1 || string(lines[0]) != `{"msg":"hello"}` {
			t.Fatalf("shipped %q", lines)
		}
	case <-time.After(time.Second):
		t.Fatal("buffered log line was not shipped")
	}
}

func TestFlushLogsSendsEverythingBufferedAtOnce(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 64)}
	w := &Runtime{stream: stream, logs: &logBuffer{}}
	// More than one batch, written just before the agent stops.
	for i := 0; i < logBatchLines+5; i++ {
		_, _ = w.logs.Write([]byte(`{"msg":"last words"}`))
	}

	w.flushLogs()

	sent := 0
	for len(stream.sent) > 0 {
		sent += len((<-stream.sent).GetLogBatch().GetLines())
	}
	if sent != logBatchLines+5 {
		t.Fatalf("flushed %d lines, want %d", sent, logBatchLines+5)
	}
	if left := w.logs.take(1); len(left) != 0 {
		t.Fatalf("%d line(s) left in the buffer after a flush", len(left))
	}
}
