package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestParseLevel(t *testing.T) {
	cases := map[string]slog.Level{
		"Debug":    slog.LevelDebug,
		"INFO":     slog.LevelInfo,
		"warn":     slog.LevelWarn,
		"WARNING":  slog.LevelWarn,
		"error":    slog.LevelError,
		"nonsense": slog.LevelInfo,
	}
	for input, want := range cases {
		if got := ParseLevel(input); got != want {
			t.Errorf("ParseLevel(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestSinkReceivesJSONWithTraceFromContext(t *testing.T) {
	var buffer bytes.Buffer
	SetSink(&buffer)
	t.Cleanup(func() { SetSink(nil) })

	ctx := WithTrace(context.Background(), "trace-1")
	if got := Trace(ctx); got != "trace-1" {
		t.Fatalf("Trace = %q, want trace-1", got)
	}
	slog.InfoContext(ctx, "agent command", KeyDevice, "dev-1", "kind", "run_job")

	var line map[string]any
	if err := json.Unmarshal(buffer.Bytes(), &line); err != nil {
		t.Fatalf("sink did not receive one JSON line: %v (%q)", err, buffer.String())
	}
	for key, want := range map[string]string{
		"msg": "agent command", "level": "INFO", KeyTrace: "trace-1", KeyDevice: "dev-1", "kind": "run_job",
	} {
		if line[key] != want {
			t.Errorf("%s = %v, want %s", key, line[key], want)
		}
	}

	// The printf helpers reach the sink too, without a trace.
	buffer.Reset()
	Warn("disk %s is full", "/data")
	line = nil
	if err := json.Unmarshal(buffer.Bytes(), &line); err != nil || line["msg"] != "disk /data is full" {
		t.Fatalf("helper line = %v, %v", line, err)
	}
	if _, ok := line[KeyTrace]; ok {
		t.Fatal("a line without a trace must not carry the key")
	}
}
