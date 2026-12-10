package logstore

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

// Reading the log store: filtered, newest-first queries for the Logs
// page, plus Flush for callers that need queued lines persisted now.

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
	// After returns lines newer than this ID, oldest first, for live
	// refresh: the client already shows everything up to After, so only the
	// gap since then travels. Mutually exclusive with Before.
	After int64
	Limit int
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
		marks := database.Placeholders(len(levels))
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
	if filter.After > 0 {
		add("id > ?", filter.After)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	args = append(args, limit)

	order := "DESC"
	if filter.After > 0 {
		order = "ASC"
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, level, source, device_id, trace, msg, attrs, kind, span_id, code FROM logs
		WHERE `+strings.Join(where, " AND ")+` ORDER BY id `+order+` LIMIT ?`, args...)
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
