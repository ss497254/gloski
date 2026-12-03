package logstore

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenUpgradesOldLogStoreBeforeCreatingSpanIndexes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs.db")
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// The shape before span support: no kind or span_id columns.
	if _, err := old.Exec(`CREATE TABLE logs (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		ts INTEGER NOT NULL,
		level TEXT NOT NULL,
		source TEXT NOT NULL,
		device_id TEXT NOT NULL DEFAULT '',
		trace TEXT NOT NULL DEFAULT '',
		msg TEXT NOT NULL,
		attrs TEXT NOT NULL DEFAULT '{}'
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(`INSERT INTO logs (ts, level, source, msg) VALUES (1, 'info', 'master', 'old line')`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open() on an old logs.db failed: %v", err)
	}
	defer store.Close()
	entries, err := store.Query(context.Background(), Filter{})
	if err != nil || len(entries) != 1 {
		t.Fatalf("old history lost after upgrade: %d, %v", len(entries), err)
	}
	if entries[0].Message != "old line" || entries[0].Kind != "log" {
		t.Fatalf("old line after upgrade = %+v", entries[0])
	}
}

func TestSpanRowsAreQueryable(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	store.Add(SourceMaster, "", []byte(`{"time":"`+stamp+`","level":"DEBUG","msg":"span","span_kind":"span","op":"GET /api/devices","span_id":"s1","parent_span_id":"","trace":"tr-1","ms":4}`))
	store.Add(SourceMaster, "", []byte(`{"time":"`+stamp+`","level":"INFO","msg":"api","kind":"run_job","trace":"tr-1"}`))
	store.Flush()

	spans, err := store.Query(context.Background(), Filter{Kind: "span", Trace: "tr-1"})
	if err != nil || len(spans) != 1 {
		t.Fatalf("spans = %d, %v; want 1", len(spans), err)
	}
	if spans[0].SpanID != "s1" || spans[0].Kind != "span" {
		t.Fatalf("span row = %+v", spans[0])
	}
	lines, err := store.Query(context.Background(), Filter{Kind: "log"})
	if err != nil || len(lines) != 1 {
		t.Fatalf("log lines = %d, %v; want 1", len(lines), err)
	}
	if string(lines[0].Attrs) == "" || !strings.Contains(string(lines[0].Attrs), `"kind":"run_job"`) {
		t.Fatalf("command kind was lost from attrs: %s", lines[0].Attrs)
	}
}

func TestAddQueryAndPrune(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := context.Background()

	// Stamps are relative to now: a line dated outside the retention window is
	// treated as coming from a wrong clock and restamped.
	stamp := func(offset time.Duration) string {
		return time.Now().UTC().Add(offset).Format(time.RFC3339Nano)
	}
	writer := store.Writer()
	_, _ = writer.Write([]byte(`{"time":"` + stamp(-3*time.Second) + `","level":"INFO","msg":"agent command","trace":"t1","device":"dev-1","kind":"run_job"}`))
	store.Add(SourceAgent, "dev-1", []byte(`{"time":"`+stamp(-2*time.Second)+`","level":"ERROR","msg":"job failed","trace":"t1","exit_code":2}`))
	store.Add(SourceAgent, "dev-2", []byte(`{"time":"`+stamp(-time.Second)+`","level":"DEBUG","msg":"heartbeat sent"}`))
	store.Add(SourceAgent, "dev-2", []byte(`not json`))
	// A device with no clock battery: the line is kept under the arrival time.
	store.Add(SourceAgent, "dev-3", []byte(`{"time":"1970-01-01T00:00:05Z","level":"WARN","msg":"booted"}`))
	store.Flush()

	all, err := store.Query(ctx, Filter{})
	if err != nil || len(all) != 4 {
		t.Fatalf("all = %d lines, %v; want 4", len(all), err)
	}
	if all[0].Message != "booted" || time.Since(all[0].Time) > time.Minute {
		t.Fatalf("newest line = %q at %s, want the restamped boot line", all[0].Message, all[0].Time)
	}
	all = all[1:]
	if all[0].Message != "heartbeat sent" {
		t.Fatalf("second newest line, got %q", all[0].Message)
	}

	// One trace links the master's line and the agent's line.
	traced, _ := store.Query(ctx, Filter{Trace: "t1"})
	if len(traced) != 2 || traced[0].Source != SourceAgent || traced[1].Source != SourceMaster {
		t.Fatalf("trace t1 = %+v", traced)
	}
	// An agent line without a device attribute belongs to the sending device.
	if traced[0].DeviceID != "dev-1" || string(traced[0].Attrs) != `{"exit_code":2}` {
		t.Fatalf("agent line = %+v", traced[0])
	}

	if got, _ := store.Query(ctx, Filter{Level: "error"}); len(got) != 1 || got[0].Level != "error" {
		t.Fatalf("level>=warn = %+v", got)
	}
	if got, _ := store.Query(ctx, Filter{DeviceID: "dev-2"}); len(got) != 1 {
		t.Fatalf("device filter = %+v", got)
	}
	if got, _ := store.Query(ctx, Filter{Text: "run_job"}); len(got) != 1 {
		t.Fatalf("text filter = %+v", got)
	}
	if got, _ := store.Query(ctx, Filter{Before: all[0].ID, Limit: 1}); len(got) != 1 || got[0].ID != all[1].ID {
		t.Fatalf("paging = %+v", got)
	}

	// Seen from eight days ahead, every line above is past retention.
	if err := store.prune(time.Now().Add(8 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if left, _ := store.Query(ctx, Filter{}); len(left) != 0 {
		t.Fatalf("%d lines survived pruning", len(left))
	}
}

func TestQueryFiltersByCode(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	store.Add(SourceMaster, "", []byte(`{"time":"`+stamp+`","level":"WARN","msg":"api","code":"agent_offline","status":502}`))
	store.Add(SourceMaster, "", []byte(`{"time":"`+stamp+`","level":"WARN","msg":"lifecycle: agent did not connect","code":"ssh_unreachable"}`))
	store.Add(SourceMaster, "", []byte(`{"time":"`+stamp+`","level":"INFO","msg":"plain line"}`))
	store.Flush()

	entries, err := store.Query(context.Background(), Filter{Code: "agent_offline"})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Code != "agent_offline" || entries[0].Message != "api" {
		t.Fatalf("code filter = %+v", entries)
	}
	if strings.Contains(string(entries[0].Attrs), `"code"`) {
		t.Fatalf("code should be a column, not left in attrs: %s", entries[0].Attrs)
	}
}
