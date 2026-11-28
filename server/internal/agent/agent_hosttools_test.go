package agent

import (
	"strings"
	"testing"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestHostToolValidatesBeforeRunning(t *testing.T) {
	w := &Runtime{}

	cases := []struct {
		kind, op, name, want string
	}{
		{"bogus", "list", "", "unsupported host tool kind"},
		{"service", "bogus", "", "unsupported operation"},
		{"service", "start", "bad;rm -rf /", "invalid systemd unit name"},
		{"service", "list", "nginx.service", "name must be empty for list"},
		{"container", "stop", "bad name", "invalid container name or ID"},
		{"container", "restart", "a;id", "invalid container name or ID"},
	}
	for _, tc := range cases {
		_, err := w.runHostTool(tc.kind, tc.op, tc.name)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("runHostTool(%q,%q,%q) error = %v, want %q", tc.kind, tc.op, tc.name, err, tc.want)
		}
	}
}

func TestParseContainersDockerAndPodmanShapes(t *testing.T) {
	docker := []byte("{\"ID\":\"abc\",\"Names\":\"web\",\"State\":\"running\"}\n{\"ID\":\"def\",\"Names\":\"db\",\"State\":\"exited\"}\n")
	rows := parseContainers(docker)
	if len(rows) != 2 || containerLabel(rows[0]) != "web" {
		t.Fatalf("docker rows = %+v", rows)
	}

	podman := []byte("[\n {\"Id\":\"abc\",\"Names\":[\"web\"],\"State\":\"running\"},\n {\"Id\":\"def\",\"Names\":[\"db\"],\"State\":\"exited\"}\n]\n")
	rows = parseContainers(podman)
	if len(rows) != 2 || containerLabel(rows[0]) != "web" {
		t.Fatalf("podman rows = %+v", rows)
	}
}

func TestHandleHostToolReportsInvalidRequest(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 4)}
	w := &Runtime{stream: stream}
	w.handleHostTool("req-1", &agentv1.HostToolRequest{
		Kind: "service",
		Op:   "start",
		Name: "bad;id",
	})
	msg := <-stream.sent
	result := msg.GetHostToolResult()
	if result == nil || result.GetJson() != "" || !strings.Contains(result.GetError(), "invalid systemd unit name") {
		t.Fatalf("unexpected host tool result: %+v", result)
	}
	if msg.GetRequestId() != "req-1" {
		t.Fatalf("request id = %q, want req-1", msg.GetRequestId())
	}
}
