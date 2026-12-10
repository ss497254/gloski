package jobs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

// PruneFinished deletes terminal jobs older than cutoff along with their
// logs. Running and pending jobs are never touched.
func (s *Store) PruneFinished(cutoff time.Time) (int64, error) {
	ids, err := s.jobIDs(`
		SELECT id FROM agent_jobs
		WHERE status NOT IN (?, ?) AND COALESCE(finished_at, created_at) < ?`,
		JobPending, JobRunning, cutoff)
	if err != nil {
		return 0, err
	}
	result, err := s.db.Exec(`
		DELETE FROM agent_jobs
		WHERE status NOT IN (?, ?) AND COALESCE(finished_at, created_at) < ?`,
		JobPending, JobRunning, cutoff)
	if err != nil {
		return 0, err
	}
	// Rows go first: a file left behind by a failed removal is only wasted
	// space, while a row without its file would show an empty log.
	if err := s.removeLogs(ids); err != nil {
		return 0, err
	}
	for _, id := range ids {
		s.forgetPending(id)
	}
	return result.RowsAffected()
}

// jobIDs returns the job IDs selected by query.
func (s *Store) jobIDs(query string, args ...interface{}) ([]string, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// DeleteDevice removes every job and log belonging to a device, and its
// recorded actions in the same transaction.
func (s *Store) DeleteDevice(deviceID string) error {
	ids, err := s.jobIDs(`SELECT id FROM agent_jobs WHERE device_id = ?`, deviceID)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM agent_jobs WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM device_actions WHERE device_id = ?`, deviceID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, id := range ids {
		s.forgetPending(id)
	}
	return s.removeLogs(ids)
}

// Job timestamps are read as-is: a job that never started has no start time,
// and substituting created_at invents a fact the API cannot justify.
const jobColumns = `id, device_id, COALESCE(script_id, ''), COALESCE(run_kind, 'adhoc'),
	command, COALESCE(cwd, ''), status, COALESCE(pid, 0),
	exit_code, COALESCE(error, ''), created_at, started_at, finished_at`

func scanJob(row database.RowScanner) (*Job, error) {
	var job Job
	var created, started, finished interface{}
	if err := row.Scan(&job.ID, &job.DeviceID, &job.ScriptID, &job.RunKind,
		&job.Command, &job.CWD, &job.Status, &job.PID,
		&job.ExitCode, &job.Error, &created, &started, &finished); err != nil {
		return nil, err
	}
	job.CreatedAt = scanJobTime(created)
	job.StartedAt = scanJobTime(started)
	job.FinishedAt = scanJobTime(finished)
	return &job, nil
}

// List returns jobs for a device, newest first.
func (s *Store) List(deviceID string) ([]Job, error) {
	return s.queryJobs(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE device_id = ? ORDER BY created_at DESC LIMIT ?`, deviceID, deviceJobListLimit)
}

// deviceJobListLimit bounds a device's history: a long-lived device can have
// thousands of jobs, and the page only needs the recent ones.
const deviceJobListLimit = 200

// queryJobs runs a job query and scans every row, so list variants differ only
// in their SQL.
func (s *Store) queryJobs(query string, args ...interface{}) ([]Job, error) {
	rows, err := s.db.Query(query, args...)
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

// GetJobs loads many jobs by ID in one query, for callers reconciling a
// list of targets (the service reconciler) instead of one Get per target.
// IDs with no row are simply absent from the result.
func (s *Store) GetJobs(ids []string) (map[string]Job, error) {
	out := make(map[string]Job, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT `+jobColumns+` FROM agent_jobs WHERE id IN (`+database.Placeholders(len(ids))+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out[job.ID] = *job
	}
	return out, rows.Err()
}

// Get returns one job.
func (s *Store) Get(id string) (*Job, error) {
	row := s.db.QueryRow(`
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
func (s *Store) Recent(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = defaultJobLimit
	}
	return s.queryJobs(`
		SELECT `+jobColumns+`
		FROM agent_jobs ORDER BY created_at DESC LIMIT ?`, limit)
}

// defaultJobLimit keeps fleet-wide lists bounded when a caller asks for zero.
const defaultJobLimit = 10

// ProblemCountsByDevice counts failed and abandoned jobs per device without
// the fleet-wide limit used by ProblemJobs. The matrix needs every device's
// count, not just the ten newest problems in the fleet.
func (s *Store) ProblemCountsByDevice(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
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

// ProblemJobsForDevice returns failed or abandoned jobs for one device,
// newest first (the per-device events timeline).
func (s *Store) ProblemJobsForDevice(deviceID string, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = defaultJobLimit
	}
	return s.queryJobs(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE device_id = ? AND status IN (?, ?) ORDER BY created_at DESC LIMIT ?`,
		deviceID, JobFailed, JobAbandoned, limit)
}

// ProblemJobs returns failed or abandoned jobs across all fleet.
func (s *Store) ProblemJobs(limit int) ([]Job, error) {
	if limit <= 0 {
		limit = defaultJobLimit
	}
	return s.queryJobs(`
		SELECT `+jobColumns+`
		FROM agent_jobs WHERE status IN (?, ?) ORDER BY created_at DESC LIMIT ?`,
		JobFailed, JobAbandoned, limit)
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

// jobTimeLayouts are the timestamp spellings the SQLite driver and older
// rows have used; tried in order, most specific first.
var jobTimeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05+00:00",
	"2006-01-02 15:04:05.999999999 -0700 MST",
	"2006-01-02 15:04:05 -0700 MST",
	"2006-01-02 15:04:05",
}

func parseJobTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range jobTimeLayouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	return time.Time{}
}
