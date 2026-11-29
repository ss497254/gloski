// Package jobs persists master-owned tasks, statuses, and streamed logs.
package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/database"
)

// ErrJobNotFound means no job exists with that ID.
var ErrJobNotFound = errors.New("job not found")

// Job status values stored by the master.
const (
	JobPending   = "pending"
	JobRunning   = "running"
	JobFinished  = "finished"
	JobFailed    = "failed"
	JobStopped   = "stopped"
	JobAbandoned = "abandoned"
)

// Job log limits. A chatty job must not fill the master's disk, so each job
// keeps at most 10 MB and finished jobs are removed after 30 days.
const (
	maxJobLogBytes = 10 << 20
	JobRetention   = 30 * 24 * time.Hour
)

const truncationNotice = "\n[gloski: job log truncated after 10 MB]\n"

// Job is a master-owned task executed by an agent.
type Job struct {
	ID         string    `json:"id"`
	DeviceID   string    `json:"device_id,omitempty"`
	ScriptID   string    `json:"script_id,omitempty"`
	RunKind    string    `json:"run_kind,omitempty"`
	Command    string    `json:"command"`
	CWD        string    `json:"cwd,omitempty"`
	Status     string    `json:"status"`
	PID        int       `json:"pid,omitempty"`
	Detached   bool      `json:"detached,omitempty"`
	ExitCode   int       `json:"exit_code,omitempty"`
	Error      string    `json:"error,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

// LogDelta is one contiguous output slice persisted for a job.
type LogDelta struct {
	JobID       string `json:"job_id"`
	StartOffset int64  `json:"start_offset"`
	EndOffset   int64  `json:"end_offset"`
	Data        string `json:"data"`
	Stderr      bool   `json:"stderr,omitempty"`
}

// LogPage is one byte-addressed slice returned by paginated log reads.
type LogPage struct {
	Text          string `json:"text"`
	StartOffset   int64  `json:"start_offset"`
	EndOffset     int64  `json:"end_offset"`
	TotalBytes    int64  `json:"total_bytes"`
	HasMoreBefore bool   `json:"has_more_before"`
	HasMoreAfter  bool   `json:"has_more_after"`
}

// Store persists jobs and their streamed logs in the master database.
type Store struct {
	db *sql.DB

	mu      sync.Mutex
	pending map[string][]byte // trailing incomplete UTF-8 held for the next delta
}

// NewStore creates the master-side job store after database migrations run.
func NewStore(db *database.Database) *Store {
	return &Store{db: db.DB(), pending: make(map[string][]byte)}
}

// Create stores a new pending ad-hoc job.
func (t *Store) Create(deviceID, command, cwd string) (*Job, error) {
	return t.CreateRun(deviceID, command, cwd, "", "adhoc", false)
}

// CreateRun stores a new pending job linked to an optional script and execution mode.
func (t *Store) CreateRun(deviceID, command, cwd, scriptID, runKind string, detached bool) (*Job, error) {
	if runKind == "" {
		runKind = "adhoc"
	}
	job := &Job{
		ID:        uuid.NewString(),
		DeviceID:  deviceID,
		ScriptID:  scriptID,
		RunKind:   runKind,
		Command:   command,
		CWD:       cwd,
		Status:    JobPending,
		Detached:  detached,
		CreatedAt: time.Now().UTC(),
	}
	_, err := t.db.Exec(`
		INSERT INTO agent_jobs (id, device_id, script_id, run_kind, command, cwd, status, detached, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, deviceID, scriptID, runKind, command, cwd, JobPending, detached, job.CreatedAt)
	if err != nil {
		return nil, err
	}
	return job, nil
}

// SetPID records the remote OS PID (and whether the process is detached) for a running job.
func (t *Store) SetPID(id string, pid int, detached bool) error {
	_, err := t.db.Exec(`UPDATE agent_jobs SET pid = ?, detached = ? WHERE id = ?`, pid, detached, id)
	return err
}

// ActiveBlockingCount returns how many non-detached jobs are pending or running on a device.
// Detached services survive agent restarts and do not block agent upgrades.
func (t *Store) ActiveBlockingCount(deviceID string) (int, error) {
	var count int
	err := t.db.QueryRow(`
		SELECT COUNT(*) FROM agent_jobs
		WHERE device_id = ? AND status IN (?, ?) AND detached = 0`,
		deviceID, JobPending, JobRunning).Scan(&count)
	return count, err
}

// ActiveTaskStatus returns how many non-service jobs are pending or running on
// a device, along with their distinct non-empty script IDs.
func (t *Store) ActiveTaskStatus(deviceID string) (int, []string, error) {
	rows, err := t.db.Query(`
		SELECT script_id FROM agent_jobs
		WHERE device_id = ? AND status IN (?, ?) AND run_kind != 'service'`,
		deviceID, JobPending, JobRunning)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()

	var total int
	var scriptIDs []string
	seen := make(map[string]bool)
	for rows.Next() {
		var scriptID string
		if err := rows.Scan(&scriptID); err != nil {
			return 0, nil, err
		}
		total++
		if scriptID != "" && !seen[scriptID] {
			seen[scriptID] = true
			scriptIDs = append(scriptIDs, scriptID)
		}
	}
	return total, scriptIDs, rows.Err()
}

// MarkRunning transitions a job to running.
func (t *Store) MarkRunning(id string) error {
	_, err := t.db.Exec(`UPDATE agent_jobs SET status = ?, started_at = ? WHERE id = ?`, JobRunning, time.Now().UTC(), id)
	return err
}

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
	tx, err := t.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var last uint64
	var logBytes int64
	var truncated bool
	if err := tx.QueryRow(`SELECT last_seq, log_bytes, log_truncated FROM agent_jobs WHERE id = ?`, id).Scan(&last, &logBytes, &truncated); err != nil {
		if err == sql.ErrNoRows {
			t.mu.Lock()
			delete(t.pending, id)
			t.mu.Unlock()
			return nil, nil // job was deleted; discard its output
		}
		return nil, err
	}
	now := time.Now().UTC()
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
			wrote, err := appendChunk(tx, id, []byte(gapNotice), true, now, &logBytes, &truncated)
			if err != nil {
				return nil, err
			}
			emitted.Write(wrote)
		}
		last = seq
	}
	wrote, err := appendChunk(tx, id, chunk, stderr, now, &logBytes, &truncated)
	if err != nil {
		return nil, err
	}
	emitted.Write(wrote)
	// last_seq advances even when the cap drops the chunk, so a reconnect
	// does not replay output the master has already decided to discard.
	if _, err := tx.Exec(`UPDATE agent_jobs SET last_seq = ?, log_bytes = ?, log_truncated = ? WHERE id = ?`,
		last, logBytes, truncated, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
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

// splitUTF8Edge returns the part of b that is safe to emit as text and the
// trailing bytes of a rune cut in half by a chunk or page boundary. Those bytes
// stay in the log; for live deltas they are held until the next chunk completes
// the character.
func splitUTF8Edge(b []byte) ([]byte, []byte) {
	if len(b) == 0 {
		return b, nil
	}
	last := len(b) - 1
	for last >= 0 && b[last]&0xC0 == 0x80 {
		last--
	}
	if last < 0 || !utf8.FullRune(b[last:]) {
		return b[:max(last, 0)], b[max(last, 0):]
	}
	return b, nil
}

// appendChunk stores one log chunk unless the job is already at its limit. The
// chunk that crosses the limit is replaced by a single truncation notice. It
// updates logBytes and truncated; the caller writes them back to the job row.
func appendChunk(tx *sql.Tx, id string, chunk []byte, stderr bool, now time.Time, logBytes *int64, truncated *bool) ([]byte, error) {
	if *truncated {
		return nil, nil
	}
	written := chunk
	isStderr := stderr
	capLimit := maxJobLogBytes - int64(len(truncationNotice))
	if *logBytes+int64(len(chunk)) > capLimit {
		written = []byte(truncationNotice)
		isStderr = true
		*truncated = true
	}
	startOffset := *logBytes
	endOffset := startOffset + int64(len(written))
	if _, err := tx.Exec(`
		INSERT INTO agent_job_logs (job_id, chunk, stderr, start_offset, end_offset, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		id, written, isStderr, startOffset, endOffset, now); err != nil {
		return nil, err
	}
	*logBytes = endOffset
	return written, nil
}

// Resume reports how to pick up a job an agent says it still holds: the
// newest chunk stored, and whether the master is still waiting on the job.
// Only a missing row means the master is not waiting; any other error is
// returned so callers cannot mistake it for permission to forget a live job.
func (t *Store) Resume(deviceID, id string) (ackedSeq uint64, active bool, err error) {
	var status string
	err = t.db.QueryRow(`SELECT last_seq, status FROM agent_jobs WHERE id = ? AND device_id = ?`, id, deviceID).Scan(&ackedSeq, &status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return ackedSeq, status == JobPending || status == JobRunning, nil
}

// AbandonMissing marks a device's unfinished jobs as abandoned unless the
// agent still holds them. It is the reckoning after a reconnect: a job the
// agent no longer knows about died with a previous agent process.
func (t *Store) AbandonMissing(deviceID string, held map[string]bool, reason string) error {
	_, err := t.AbandonMissingIDs(deviceID, held, reason)
	return err
}

// AbandonMissingIDs marks a device's missing unfinished jobs as abandoned and
// returns their IDs so callers can broadcast updates.
func (t *Store) AbandonMissingIDs(deviceID string, held map[string]bool, reason string) ([]string, error) {
	rows, err := t.db.Query(`SELECT id FROM agent_jobs WHERE device_id = ? AND status IN (?, ?)`, deviceID, JobPending, JobRunning)
	if err != nil {
		return nil, err
	}
	var missing []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		if !held[id] {
			missing = append(missing, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var abandoned []string
	for _, id := range missing {
		if err := t.Abandon(id, reason); err != nil {
			return abandoned, err
		}
		abandoned = append(abandoned, id)
	}
	return abandoned, nil
}

// Abandon gives up on one unfinished job.
func (t *Store) Abandon(id, reason string) error {
	_, err := t.db.Exec(`
		UPDATE agent_jobs SET status = ?, error = ?, finished_at = ?
		WHERE id = ? AND status IN (?, ?)`,
		JobAbandoned, reason, time.Now().UTC(), id, JobPending, JobRunning)
	return err
}

// Logs returns the complete log as lines.
func (t *Store) Logs(id string) ([]string, error) {
	rows, err := t.db.Query(`SELECT chunk FROM agent_job_logs WHERE job_id = ? ORDER BY id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var buffer bytes.Buffer
	lines := []string{}
	for rows.Next() {
		var chunk []byte
		if err := rows.Scan(&chunk); err != nil {
			return nil, err
		}
		for _, b := range chunk {
			if b == '\n' {
				lines = append(lines, strings.TrimSuffix(buffer.String(), "\r"))
				buffer.Reset()
				continue
			}
			buffer.WriteByte(b)
		}
	}
	if buffer.Len() > 0 {
		lines = append(lines, buffer.String())
	}
	return lines, rows.Err()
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

	rows, err := t.db.Query(`
		SELECT start_offset, end_offset, chunk
		FROM agent_job_logs
		WHERE job_id = ? AND end_offset > ? AND start_offset < ?
		  AND start_offset >= (
			SELECT COALESCE(MAX(start_offset), 0) FROM agent_job_logs
			WHERE job_id = ? AND start_offset <= ?)
		ORDER BY id ASC`,
		id, rangeStart, rangeEnd, id, rangeStart)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var buf bytes.Buffer
	actualStart := int64(-1)
	actualEnd := rangeStart
	for rows.Next() {
		var cs, ce int64
		var chunk []byte
		if err := rows.Scan(&cs, &ce, &chunk); err != nil {
			return nil, err
		}
		sliceStart := max(cs, rangeStart) - cs
		sliceEnd := min(ce, rangeEnd) - cs
		if sliceEnd <= sliceStart || int(sliceStart) >= len(chunk) {
			continue
		}
		if int(sliceEnd) > len(chunk) {
			sliceEnd = int64(len(chunk))
		}
		if actualStart < 0 {
			actualStart = cs + sliceStart
		}
		actualEnd = cs + sliceEnd
		buf.Write(chunk[sliceStart:sliceEnd])
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if actualStart < 0 {
		actualStart = rangeStart
		actualEnd = rangeStart
	}

	raw := buf.Bytes()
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

// Finish records a job's terminal result. stopped marks a job the user
// cancelled. A job that already reached a terminal state is left alone, so a
// late result cannot overwrite it.
func (t *Store) Finish(id string, exitCode int, errMsg string, stopped bool) error {
	status := JobFinished
	switch {
	case stopped:
		status = JobStopped
		errMsg = ""
	case errMsg != "" || exitCode != 0:
		status = JobFailed
	}
	_, err := t.db.Exec(`
		UPDATE agent_jobs SET status = ?, exit_code = ?, error = ?, finished_at = ?
		WHERE id = ? AND status IN (?, ?)`,
		status, exitCode, nullable(errMsg), time.Now().UTC(), id, JobPending, JobRunning)
	return err
}

// PruneFinished deletes terminal jobs older than cutoff along with their
// logs. Running and pending jobs are never touched.
func (t *Store) PruneFinished(cutoff time.Time) (int64, error) {
	tx, err := t.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		DELETE FROM agent_job_logs WHERE job_id IN (
			SELECT id FROM agent_jobs
			WHERE status NOT IN (?, ?) AND COALESCE(finished_at, created_at) < ?)`,
		JobPending, JobRunning, cutoff); err != nil {
		return 0, err
	}
	result, err := tx.Exec(`
		DELETE FROM agent_jobs
		WHERE status NOT IN (?, ?) AND COALESCE(finished_at, created_at) < ?`,
		JobPending, JobRunning, cutoff)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// DeleteDevice removes every job and log belonging to a device. The master
// calls this as its single "forget device" hook, so the other per-device result
// tables are cleared in the same transaction here too.
func (t *Store) DeleteDevice(deviceID string) error {
	tx, err := t.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`
		DELETE FROM agent_job_logs
		WHERE job_id IN (SELECT id FROM agent_jobs WHERE device_id = ?)`, deviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM agent_jobs WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM check_results WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM device_actions WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	return tx.Commit()
}

// Job timestamps are read as-is: a job that never started has no start time,
// and substituting created_at invents a fact the API cannot justify.
const jobColumns = `id, device_id, COALESCE(script_id, ''), COALESCE(run_kind, 'adhoc'),
	command, COALESCE(cwd, ''), status, COALESCE(pid, 0), COALESCE(detached, 0),
	exit_code, COALESCE(error, ''), created_at, started_at, finished_at`

type jobScanner interface {
	Scan(dest ...interface{}) error
}

func scanJob(row jobScanner) (*Job, error) {
	var job Job
	var created, started, finished interface{}
	if err := row.Scan(&job.ID, &job.DeviceID, &job.ScriptID, &job.RunKind,
		&job.Command, &job.CWD, &job.Status, &job.PID, &job.Detached,
		&job.ExitCode, &job.Error, &created, &started, &finished); err != nil {
		return nil, err
	}
	job.CreatedAt = scanJobTime(created)
	job.StartedAt = scanJobTime(started)
	job.FinishedAt = scanJobTime(finished)
	return &job, nil
}

// List returns jobs for a device, newest first.
func (t *Store) List(deviceID string) ([]Job, error) {
	rows, err := t.db.Query(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE device_id = ? ORDER BY created_at DESC LIMIT 200`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// Get returns one job.
func (t *Store) Get(id string) (*Job, error) {
	row := t.db.QueryRow(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE id = ?`, id)
	job, err := scanJob(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrJobNotFound
		}
		return nil, fmt.Errorf("load job %s: %w", id, err)
	}
	return job, nil
}

// Recent returns the newest jobs across all fleet.
func (t *Store) Recent(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := t.db.Query(`
		SELECT `+jobColumns+`
		FROM agent_jobs ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// ProblemCountsByDevice counts failed and abandoned jobs per device without
// the fleet-wide limit used by ProblemJobs. The matrix needs every device's
// count, not just the ten newest problems in the fleet.
func (t *Store) ProblemCountsByDevice(ctx context.Context) (map[string]int, error) {
	rows, err := t.db.QueryContext(ctx, `
		SELECT device_id, COUNT(*) FROM agent_jobs
		WHERE status IN (?, ?) GROUP BY device_id`, JobFailed, JobAbandoned)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var deviceID string
		var count int
		if err := rows.Scan(&deviceID, &count); err != nil {
			return nil, err
		}
		counts[deviceID] = count
	}
	return counts, rows.Err()
}

// ProblemJobs returns failed or abandoned jobs across all fleet.
func (t *Store) ProblemJobs(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := t.db.Query(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE status IN (?, ?) ORDER BY created_at DESC LIMIT ?`,
		JobFailed, JobAbandoned, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	jobs := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	return jobs, rows.Err()
}

// Delete removes a job and its logs.
func (t *Store) Delete(id string) error {
	tx, err := t.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM agent_job_logs WHERE job_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM agent_jobs WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// scanJobTime accepts the shapes SQLite returns: a time.Time for a timestamp,
// strings or bytes for text columns, and nil for one that was never set.
func scanJobTime(value interface{}) time.Time {
	switch typed := value.(type) {
	case time.Time:
		return typed
	case string:
		return parseJobTime(typed)
	case []byte:
		return parseJobTime(string(typed))
	default:
		return time.Time{}
	}
}

func parseJobTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05+00:00",
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02 15:04:05",
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

func nullable(value string) interface{} {
	if value == "" {
		return nil
	}
	return value
}

// Active counts a device's jobs that are still pending or running.
func (t *Store) Active(deviceID string) int {
	var count int
	_ = t.db.QueryRow(`
		SELECT COUNT(*) FROM agent_jobs
		WHERE device_id = ? AND status IN ('pending', 'running')`, deviceID).Scan(&count)
	return count
}
