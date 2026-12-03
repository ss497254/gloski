// Package logstore keeps the master's and every agent's log lines in one
// SQLite file so a problem can be traced from one place. It is separate from
// the master database on purpose: logs are bulky and disposable, and must not
// bloat the nightly backup.
//
// Lines arrive as JSON objects in the shape written by slog's JSON handler.
// They are queued and written in batches, so logging never waits on the disk.
package logstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	_ "modernc.org/sqlite" // SQLite driver
)

const (
	// SourceMaster and SourceAgent say which process wrote a line.
	SourceMaster = "master"
	SourceAgent  = "agent"

	// Retention: lines older than maxAge are deleted, and the newest maxRows
	// are kept whatever their age.
	maxAge  = 7 * 24 * time.Hour
	maxRows = 500_000

	queueSize     = 4096
	flushInterval = time.Second
	pruneInterval = 10 * time.Minute

	defaultLimit = 200
	maxLimit     = 1000
)

const schema = `
CREATE TABLE IF NOT EXISTS logs (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	ts        INTEGER NOT NULL,          -- unix milliseconds, from the writer's clock
	level     TEXT NOT NULL,
	source    TEXT NOT NULL,             -- master or agent
	device_id TEXT NOT NULL DEFAULT '',  -- device the line is about, if any
	trace     TEXT NOT NULL DEFAULT '',
	msg       TEXT NOT NULL,
	attrs     TEXT NOT NULL DEFAULT '{}', -- remaining attributes as a JSON object
	kind      TEXT NOT NULL DEFAULT 'log', -- "span" for timed operations
	span_id   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_logs_ts ON logs(ts);
CREATE INDEX IF NOT EXISTS idx_logs_device ON logs(device_id, id);
CREATE INDEX IF NOT EXISTS idx_logs_trace ON logs(trace) WHERE trace != '';
`

// Entry is one stored log line.
type Entry struct {
	ID       int64           `json:"id"`
	Time     time.Time       `json:"time"`
	Level    string          `json:"level"`
	Source   string          `json:"source"`
	DeviceID string          `json:"device_id,omitempty"`
	Trace    string          `json:"trace,omitempty"`
	Message  string          `json:"msg"`
	Attrs    json.RawMessage `json:"attrs,omitempty"`
	Kind     string          `json:"kind,omitempty"`
	SpanID   string          `json:"span_id,omitempty"`
	// Code is the stable error code (internal/errcode) the line carried.
	Code string `json:"code,omitempty"`
}

// Store writes and reads log lines.
type Store struct {
	db    *sql.DB
	queue chan Entry
	stop  chan struct{}
	done  chan struct{}
	// flushNow asks the writer to store what is queued and close the channel.
	flushNow chan chan struct{}

	dropMu  sync.Mutex
	dropped int
}

// Open opens (or creates) the log database and starts its writer.
func Open(path string) (*Store, error) {
	// Pragmas must be written as _pragma=name(value) for modernc.org/sqlite.
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create log schema: %w", err)
	}
	// logs.db predates span columns. Add them to an existing store so a master
	// upgrade never needs to delete the history it can already read.
	for _, statement := range []string{
		`ALTER TABLE logs ADD COLUMN kind TEXT NOT NULL DEFAULT 'log'`,
		`ALTER TABLE logs ADD COLUMN span_id TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_logs_kind_span ON logs(kind, span_id) WHERE kind = 'span'`,
		`CREATE INDEX IF NOT EXISTS idx_logs_level_ts ON logs(level, ts)`,
		`ALTER TABLE logs ADD COLUMN code TEXT NOT NULL DEFAULT ''`,
		`CREATE INDEX IF NOT EXISTS idx_logs_code ON logs(code, id) WHERE code != ''`,
	} {
		if _, err := db.Exec(statement); err != nil && !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("upgrade log schema: %w", err)
		}
	}
	store := &Store{
		db:       db,
		queue:    make(chan Entry, queueSize),
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		flushNow: make(chan chan struct{}),
	}
	go store.run()
	return store, nil
}

// Close writes what is queued and closes the database.
func (s *Store) Close() error {
	close(s.stop)
	<-s.done
	return s.db.Close()
}

// Add queues one JSON log line. deviceID is used when the line itself names no
// device, which is how an agent's lines are tied to their device. A full queue
// drops the line and counts it; logging must never block the caller.
func (s *Store) Add(source, deviceID string, line []byte) {
	entry, ok := parseLine(line)
	if !ok {
		return
	}
	entry.Source = source
	if entry.DeviceID == "" {
		entry.DeviceID = deviceID
	}
	select {
	case s.queue <- entry:
	default:
		s.dropMu.Lock()
		s.dropped++
		s.dropMu.Unlock()
	}
}

// Writer returns the sink for the master's own logger.
func (s *Store) Writer() io.Writer { return masterWriter{s} }

type masterWriter struct{ store *Store }

func (w masterWriter) Write(line []byte) (int, error) {
	w.store.Add(SourceMaster, "", line)
	return len(line), nil
}

// parseLine splits a slog JSON line into the indexed columns and the rest.
func parseLine(line []byte) (Entry, bool) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return Entry{}, false
	}
	entry := Entry{Time: time.Now().UTC()}
	take := func(key string) string {
		var value string
		if raw, ok := fields[key]; ok && json.Unmarshal(raw, &value) == nil {
			delete(fields, key)
		}
		return value
	}
	// Keep the writer's own time unless its clock is plainly wrong (a board
	// with no clock battery before NTP sync). Such a line would otherwise be
	// pruned at once, and it is often the one explaining a boot problem.
	now := entry.Time
	if stamp, err := time.Parse(time.RFC3339Nano, take("time")); err == nil &&
		stamp.After(now.Add(-maxAge)) && stamp.Before(now.Add(time.Hour)) {
		entry.Time = stamp.UTC()
	}
	entry.Level = strings.ToLower(take("level"))
	entry.Message = take("msg")
	entry.Trace = take(logger.KeyTrace)
	entry.DeviceID = take(logger.KeyDevice)
	entry.Kind = take(logger.KeyKind) // "span_kind": "span" marks a timed operation
	entry.SpanID = take(logger.KeySpan)
	entry.Code = take(logger.KeyCode)
	if len(fields) > 0 {
		entry.Attrs, _ = json.Marshal(fields)
	}
	return entry, true
}

func (s *Store) run() {
	defer close(s.done)
	flush := time.NewTicker(flushInterval)
	defer flush.Stop()
	prune := time.NewTicker(pruneInterval)
	defer prune.Stop()

	batch := make([]Entry, 0, 256)
	write := func() {
		s.dropMu.Lock()
		dropped := s.dropped
		s.dropped = 0
		s.dropMu.Unlock()
		if dropped > 0 {
			batch = append(batch, Entry{
				Time: time.Now().UTC(), Level: "warn", Source: SourceMaster,
				Message: fmt.Sprintf("log store was busy; %d lines were not stored", dropped),
			})
		}
		if len(batch) == 0 {
			return
		}
		if err := s.insert(batch); err != nil {
			// Not logged through slog: that would feed this same store.
			fmt.Fprintf(os.Stderr, "gloski: could not store %d log lines: %v\n", len(batch), err)
		}
		batch = batch[:0]
	}

	drain := func() {
		for len(s.queue) > 0 {
			batch = append(batch, <-s.queue)
		}
	}

	for {
		select {
		case entry := <-s.queue:
			batch = append(batch, entry)
			if len(batch) == cap(batch) {
				write()
			}
		case <-flush.C:
			write()
		case <-prune.C:
			if err := s.prune(time.Now()); err != nil {
				fmt.Fprintf(os.Stderr, "gloski: could not prune logs: %v\n", err)
			}
		case ack := <-s.flushNow:
			drain()
			write()
			close(ack)
		case <-s.stop:
			drain()
			write()
			return
		}
	}
}

func (s *Store) insert(batch []Entry) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statement, err := tx.Prepare(`
		INSERT INTO logs (ts, level, source, device_id, trace, msg, attrs, kind, span_id, code) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer statement.Close()
	for _, entry := range batch {
		attrs := string(entry.Attrs)
		if attrs == "" {
			attrs = "{}"
		}
		if entry.Kind == "" {
			entry.Kind = "log"
		}
		if _, err := statement.Exec(entry.Time.UnixMilli(), entry.Level, entry.Source,
			entry.DeviceID, entry.Trace, entry.Message, attrs, entry.Kind, entry.SpanID, entry.Code); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) prune(now time.Time) error {
	_, err := s.db.Exec(`
		DELETE FROM logs
		WHERE ts < ? OR id <= (SELECT COALESCE(MAX(id), 0) FROM logs) - ?`,
		now.Add(-maxAge).UnixMilli(), maxRows)
	return err
}

// Filter narrows a Query. Empty fields match everything.
type Filter struct {
	DeviceID string
	Source   string
	// Level is the lowest level to return: "warn" also returns errors.
	Level string
	Trace string
	// Kind is "span" or "log"; empty matches both.
	Kind string
	// SpanID finds every row for one timed operation.
	SpanID string
	// Code matches one stable error code, such as "agent_offline".
	Code string
	// Text must appear in the message or the attributes.
	Text string
	// Before returns lines older than this ID, for paging backwards.
	Before int64
	Limit  int
}

var levelsFrom = map[string][]string{
	"debug": {"debug", "info", "warn", "error"},
	"info":  {"info", "warn", "error"},
	"warn":  {"warn", "error"},
	"error": {"error"},
}

// Query returns matching lines, newest first.
func (s *Store) Query(ctx context.Context, filter Filter) ([]Entry, error) {
	where := []string{"1=1"}
	var args []any
	add := func(clause string, values ...any) {
		where = append(where, clause)
		args = append(args, values...)
	}
	if filter.DeviceID != "" {
		add("device_id = ?", filter.DeviceID)
	}
	if filter.Source != "" {
		add("source = ?", filter.Source)
	}
	if levels, ok := levelsFrom[strings.ToLower(filter.Level)]; ok && len(levels) < 4 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(levels)), ",")
		values := make([]any, len(levels))
		for i, level := range levels {
			values[i] = level
		}
		add("level IN ("+marks+")", values...)
	}
	if filter.Trace != "" {
		add("trace = ?", filter.Trace)
	}
	if filter.Kind != "" {
		add("kind = ?", filter.Kind)
	}
	if filter.SpanID != "" {
		add("span_id = ?", filter.SpanID)
	}
	if filter.Code != "" {
		add("code = ?", filter.Code)
	}
	if filter.Text != "" {
		add("(instr(msg, ?) > 0 OR instr(attrs, ?) > 0)", filter.Text, filter.Text)
	}
	if filter.Before > 0 {
		add("id < ?", filter.Before)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, level, source, device_id, trace, msg, attrs, kind, span_id, code FROM logs
		WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := []Entry{}
	for rows.Next() {
		var entry Entry
		var millis int64
		var attrs string
		if err := rows.Scan(&entry.ID, &millis, &entry.Level, &entry.Source,
			&entry.DeviceID, &entry.Trace, &entry.Message, &attrs, &entry.Kind, &entry.SpanID, &entry.Code); err != nil {
			return nil, err
		}
		entry.Time = time.UnixMilli(millis).UTC()
		if attrs != "" && attrs != "{}" {
			entry.Attrs = json.RawMessage(attrs)
		}
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

// Flush writes everything queued so far and returns once it is stored.
func (s *Store) Flush() {
	ack := make(chan struct{})
	select {
	case s.flushNow <- ack:
		<-ack
	case <-s.done:
	}
}
