package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
)

func TestHostToolValidatesBeforeRunning(t *testing.T) {
	w := &Runtime{}

	cases := []struct {
		kind, op, name, want string
	}{
		{"bogus", "list", "", "unsupported host tool kind"},
		{"service", "list", "", "unsupported host tool kind"},
		{"user-service", "bogus", "", "unsupported operation"},
		{"user-service", "start", "bad;rm -rf /", "invalid systemd unit name"},
		{"user-service", "list", "nginx.service", "name must be empty for list"},
		{"container", "stop", "bad name", "invalid container name or ID"},
		{"container", "restart", "a;id", "invalid container name or ID"},
		{"user-service", "logs", "bad;rm -rf /", "invalid systemd unit name"},
		{"container", "logs", "bad name", "invalid container name or ID"},
	}
	for _, tc := range cases {
		_, err := w.runHostTool(tc.kind, tc.op, tc.name)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("runHostTool(%q,%q,%q) error = %v, want %q", tc.kind, tc.op, tc.name, err, tc.want)
		}
	}
}

func TestLogsJSONCapsLinesAndBytes(t *testing.T) {
	var lines []string
	for i := 0; i < hostToolLogLines+100; i++ {
		lines = append(lines, "line")
	}
	raw, err := logsJSON("app.service", []byte(strings.Join(lines, "\n")+"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(raw, `"op":"logs"`) {
		t.Fatalf("logsJSON = %s", raw[:80])
	}
	// The exact cap is asserted through the JSON line count below.
	var decoded struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Lines) != hostToolLogLines {
		t.Fatalf("lines = %d, want %d", len(decoded.Lines), hostToolLogLines)
	}
	if raw, err := logsJSON("x", nil); err != nil || !strings.Contains(raw, `"lines":[]`) {
		t.Fatalf("empty logs = %q err=%v", raw, err)
	}
}

func TestHostToolTimeoutReportsPlainReason(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	err := hostToolError(ctx, errors.New("signal: killed"), []byte("signal: killed"))
	if err == nil || !strings.Contains(err.Error(), "timed out after 20s") || strings.Contains(err.Error(), "signal: killed") {
		t.Fatalf("timeout error = %v, want a plain timeout reason", err)
	}
	// A real failure still carries the command's own detail.
	err = hostToolError(context.Background(), errors.New("exit status 1"), []byte("unit not found"))
	if err == nil || !strings.Contains(err.Error(), "unit not found") {
		t.Fatalf("ordinary failure = %v", err)
	}
}

func TestContainerRuntimeRequiresPodman(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if _, err := containerRuntime(); err == nil || !strings.Contains(err.Error(), "podman is not installed") {
		t.Fatalf("empty PATH error = %v", err)
	}

	docker := filepath.Join(bin, "docker")
	if err := os.WriteFile(docker, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := containerRuntime(); err == nil {
		t.Fatal("docker alone must not satisfy the container runtime")
	}
	if err := os.Remove(docker); err != nil {
		t.Fatal(err)
	}

	podman := filepath.Join(bin, "podman")
	if err := os.WriteFile(podman, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path, err := containerRuntime()
	if err != nil || filepath.Base(path) != "podman" {
		t.Fatalf("containerRuntime() = %q, %v", path, err)
	}
}

func TestParseContainersPodmanShapes(t *testing.T) {
	// Podman normally emits one JSON array; the line-delimited form is kept for
	// compatibility with older output.
	lines := []byte("{\"ID\":\"abc\",\"Names\":\"web\",\"State\":\"running\"}\n{\"ID\":\"def\",\"Names\":\"db\",\"State\":\"exited\"}\n")
	rows := parseContainers(lines)
	if len(rows) != 2 || containerLabel(rows[0]) != "web" {
		t.Fatalf("line-delimited rows = %+v", rows)
	}

	podman := []byte("[\n {\"Id\":\"abc\",\"Names\":[\"web\"],\"State\":\"running\"},\n {\"Id\":\"def\",\"Names\":[\"db\"],\"State\":\"exited\"}\n]\n")
	rows = parseContainers(podman)
	if len(rows) != 2 || containerLabel(rows[0]) != "web" {
		t.Fatalf("podman rows = %+v", rows)
	}
}

func TestUserServiceUsesUserScope(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	argvPath := filepath.Join(dir, "argv.txt")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > '" + argvPath + "'\n" +
		"for a in \"$@\"; do if [ \"$a\" = list-units ]; then printf '[]\\n'; exit 0; fi; done\n"
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	w := &Runtime{}

	readArgv := func() string {
		raw, err := os.ReadFile(argvPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}

	if _, err := w.runHostTool("user-service", "start", "app.service"); err != nil {
		t.Fatal(err)
	}
	if got := readArgv(); got != "--user\nstart\napp.service\n" {
		t.Fatalf("user-service start argv = %q, want --user start app.service", got)
	}

	out, err := w.runHostTool("user-service", "list", "")
	if err != nil {
		t.Fatal(err)
	}
	if out != "[]" {
		t.Fatalf("user-service list = %q, want []", out)
	}
	if got := readArgv(); !strings.HasPrefix(got, "--user\nlist-units\n") {
		t.Fatalf("user-service list argv = %q, want --user list-units ...", got)
	}
}

func TestHandleHostToolReportsInvalidRequest(t *testing.T) {
	stream := &fakeAgentStream{sent: make(chan *agentv1.AgentMessage, 4)}
	w := &Runtime{stream: stream}
	w.handleHostTool(context.Background(), "req-1", &agentv1.HostToolRequest{
		Kind: "user-service",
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
