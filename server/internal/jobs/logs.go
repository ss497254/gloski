package jobs

import (
	"bytes"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Job log limits. A chatty job must not fill the master's disk, so each job
// keeps at most 10 MB and finished jobs are removed after 30 days.
const (
	maxJobLogBytes = 10 << 20
	JobRetention   = 30 * 24 * time.Hour
)

const truncationNotice = "\n[gloski: job log truncated after 10 MB]\n"

// gapNotice is written into a job's log where output was lost.
const gapNotice = "\n[gloski: some output was lost while the agent was disconnected]\n"

// AppendLog stores one streamed output chunk.
func (t *Store) AppendLog(id string, seq uint64, chunk []byte, stderr bool) error {
	_, err := t.AppendLogDelta(id, seq, chunk, stderr)
	return err
}

// AppendLogDelta stores one streamed output chunk and returns the contiguous
// byte-addressed delta committed to the log (or nil if dropped/empty).
// seq orders a job's chunks: one already stored is dropped (a replay after
// reconnect), and a jump is recorded as a gap. seq 0 means unnumbered output.
func (t *Store) AppendLogDelta(id string, seq uint64, chunk []byte, stderr bool) (*LogDelta, error) {
	if len(chunk) == 0 {
		return nil, nil
	}
	t.appendMu.Lock()
	defer t.appendMu.Unlock()

	var last uint64
	var logBytes int64
	var truncated bool
	if err := t.db.QueryRow(`SELECT last_seq, log_bytes, log_truncated FROM agent_jobs WHERE id = ?`, id).Scan(&last, &logBytes, &truncated); err != nil {
		if err == sql.ErrNoRows {
			t.mu.Lock()
			delete(t.pending, id)
			t.mu.Unlock()
			return nil, nil // job was deleted; discard its output
		}
		return nil, err
	}
	// A previous chunk may have ended in the middle of a UTF-8 rune. Those
	// bytes are already in the log but not yet emitted; prepend them so the
	// browser never sees a replacement character mid-text.
	t.mu.Lock()
	held := append([]byte(nil), t.pending[id]...)
	t.mu.Unlock()
	startOffset := logBytes - int64(len(held))
	var emitted bytes.Buffer
	emitted.Write(held)
	if seq != 0 {
		if seq <= last {
			return nil, nil
		}
		if seq > last+1 {
			wrote, err := t.appendChunk(id, []byte(gapNotice), &logBytes, &truncated)
			if err != nil {
				return nil, err
			}
			emitted.Write(wrote)
		}
		last = seq
	}
	wrote, err := t.appendChunk(id, chunk, &logBytes, &truncated)
	if err != nil {
		return nil, err
	}
	emitted.Write(wrote)
	// last_seq advances even when the cap drops the chunk, so a reconnect
	// does not replay output the master has already decided to discard.
	if _, err := t.db.Exec(`UPDATE agent_jobs SET last_seq = ?, log_bytes = ?, log_truncated = ? WHERE id = ?`,
		last, logBytes, truncated, id); err != nil {
		return nil, err
	}
	text, tail := splitUTF8Edge(emitted.Bytes())
	t.mu.Lock()
	if len(tail) > 0 {
		t.pending[id] = append([]byte(nil), tail...)
	} else {
		delete(t.pending, id)
	}
	t.mu.Unlock()
	if len(text) == 0 {
		return nil, nil
	}
	return &LogDelta{
		JobID:       id,
		StartOffset: startOffset,
		EndOffset:   startOffset + int64(len(text)),
		Data:        string(text),
		Stderr:      stderr,
	}, nil
}

// splitUTF8Edge returns the part of data that is safe to emit as text and the
// trailing bytes of a rune cut in half by a chunk or page boundary. Those bytes
// stay in the log; for live deltas they are held until the next chunk completes
// the character.
func splitUTF8Edge(data []byte) ([]byte, []byte) {
	if len(data) == 0 {
		return data, nil
	}
	last := len(data) - 1
	// Walk back over continuation bytes to find the start of the final rune.
	for last >= 0 && data[last]&0xC0 == 0x80 {
		last--
	}
	if last < 0 || !utf8.FullRune(data[last:]) {
		return data[:max(last, 0)], data[max(last, 0):]
	}
	return data, nil
}

// appendChunk writes one log chunk to the job's file unless the job is already
// at its limit. The chunk that crosses the limit is replaced by a single
// truncation notice. It updates logBytes and truncated; the caller writes them
// back to the job row.
func (t *Store) appendChunk(id string, chunk []byte, logBytes *int64, truncated *bool) ([]byte, error) {
	if *truncated {
		return nil, nil
	}
	written := chunk
	capLimit := maxJobLogBytes - int64(len(truncationNotice))
	if *logBytes+int64(len(chunk)) > capLimit {
		written = []byte(truncationNotice)
		*truncated = true
	}
	if err := t.writeLogAt(id, *logBytes, written); err != nil {
		return nil, err
	}
	*logBytes += int64(len(written))
	return written, nil
}

// Logs returns the complete log as lines.
func (t *Store) Logs(id string) ([]string, error) {
	var total int64
	if err := t.db.QueryRow(`SELECT COALESCE(log_bytes, 0) FROM agent_jobs WHERE id = ?`, id).Scan(&total); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return []string{}, nil
		}
		return nil, err
	}
	content, err := t.readLogRange(id, 0, total)
	if err != nil {
		return nil, err
	}

	var buffer bytes.Buffer
	lines := []string{}
	for _, b := range content {
		if b == '\n' {
			lines = append(lines, strings.TrimSuffix(buffer.String(), "\r"))
			buffer.Reset()
			continue
		}
		buffer.WriteByte(b)
	}
	if buffer.Len() > 0 {
		lines = append(lines, buffer.String())
	}
	return lines, nil
}

const (
	defaultLogPageBytes = 64 * 1024
	minLogPageBytes     = 1024
	maxLogPageBytes     = 512 * 1024
)

// LogPage returns one byte-addressed slice of a job's log using one strict
// pagination pattern:
//   - mode "tail" (default): up to limit bytes ending at total_bytes
//   - mode "before": up to limit bytes ending at offset
//   - mode "after": up to limit bytes starting at offset (used for gap recovery)
func (t *Store) LogPage(id, mode string, offset int64, limit int) (*LogPage, error) {
	if limit <= 0 {
		limit = defaultLogPageBytes
	}
	if limit < minLogPageBytes {
		limit = minLogPageBytes
	}
	if limit > maxLogPageBytes {
		limit = maxLogPageBytes
	}

	var totalBytes int64
	if err := t.db.QueryRow(`SELECT COALESCE(log_bytes, 0) FROM agent_jobs WHERE id = ?`, id).Scan(&totalBytes); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &LogPage{}, nil
		}
		return nil, err
	}
	if totalBytes == 0 {
		return &LogPage{}, nil
	}

	var rangeStart, rangeEnd int64
	switch mode {
	case "before":
		if offset <= 0 {
			return &LogPage{TotalBytes: totalBytes, HasMoreAfter: totalBytes > 0}, nil
		}
		if offset > totalBytes {
			offset = totalBytes
		}
		rangeEnd = offset
		rangeStart = max(0, rangeEnd-int64(limit))
	case "after":
		if offset < 0 {
			offset = 0
		}
		if offset >= totalBytes {
			return &LogPage{
				StartOffset:   totalBytes,
				EndOffset:     totalBytes,
				TotalBytes:    totalBytes,
				HasMoreBefore: totalBytes > 0,
			}, nil
		}
		rangeStart = offset
		rangeEnd = min(totalBytes, rangeStart+int64(limit))
	default: // "tail"
		rangeEnd = totalBytes
		rangeStart = max(0, rangeEnd-int64(limit))
	}

	raw, err := t.readLogRange(id, rangeStart, rangeEnd)
	if err != nil {
		return nil, err
	}
	actualStart := rangeStart
	actualEnd := rangeStart + int64(len(raw))
	// When slicing backwards from the middle of the stream, advance past a
	// split first line so the returned text starts at a clean line boundary
	// (only if a newline exists inside the window).
	if (mode == "" || mode == "tail" || mode == "before") && actualStart > 0 {
		if nl := bytes.IndexByte(raw, '\n'); nl >= 0 && nl+1 < len(raw) {
			raw = raw[nl+1:]
			actualStart += int64(nl + 1)
		}
	}
	// The window is cut at byte offsets, which can land inside a multi-byte
	// character. Skip a split leading rune and leave a split trailing rune to
	// the next page so Text is always valid UTF-8.
	for len(raw) > 0 && raw[0]&0xC0 == 0x80 {
		raw = raw[1:]
		actualStart++
	}
	raw, tail := splitUTF8Edge(raw)
	actualEnd -= int64(len(tail))

	return &LogPage{
		Text:          string(raw),
		StartOffset:   actualStart,
		EndOffset:     actualEnd,
		TotalBytes:    totalBytes,
		HasMoreBefore: actualStart > 0,
		HasMoreAfter:  actualEnd < totalBytes,
	}, nil
}
