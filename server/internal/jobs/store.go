// Package jobs persists master-owned tasks, statuses, and streamed logs.
package jobs

import (
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"sync"
	"time"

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

// Store persists job state in the master database and job output in one file
// per job under logDir.
type Store struct {
	db     *sql.DB
	logDir string

	// appendLocks serialises output appends per job (striped by job ID):
	// each append reads the job's offset, writes the file and then updates
	// the row, so same-job appends must not interleave, but different jobs
	// must not block each other behind one global lock.
	appendLocks [32]sync.Mutex

	mu      sync.Mutex
	pending map[string][]byte // trailing incomplete UTF-8 held for the next delta
}

// appendLockFor returns the striped lock serialising appends for one job.
func (s *Store) appendLockFor(id string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return &s.appendLocks[h.Sum32()%uint32(len(s.appendLocks))]
}

// forgetPending drops a job's held UTF-8 tail. Called when a job ends or is
// removed, so the pending map cannot leak one entry per abandoned job.
func (s *Store) forgetPending(id string) {
	s.mu.Lock()
	delete(s.pending, id)
	s.mu.Unlock()
}

// NewStore creates the master-side job store after database migrations run.
// Job output is written to logDir, which is created if missing.
func NewStore(db *database.Database, logDir string) (*Store, error) {
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return nil, fmt.Errorf("create job log directory: %w", err)
	}
	return &Store{db: db.DB(), logDir: logDir, pending: make(map[string][]byte)}, nil
}

// CreateRun stores a new pending job linked to an optional script and execution mode.
func (s *Store) CreateRun(deviceID, command, cwd, scriptID, runKind string) (*Job, error) {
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
		CreatedAt: time.Now().UTC(),
	}
	_, err := s.db.Exec(`
		INSERT INTO agent_jobs (id, device_id, script_id, run_kind, command, cwd, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, deviceID, scriptID, runKind, command, cwd, JobPending, job.CreatedAt)
	if err != nil {
		return nil, err
	}
	return job, nil
}

// SetPID records the remote OS PID for a running job.
func (s *Store) SetPID(id string, pid int) error {
	_, err := s.db.Exec(`UPDATE agent_jobs SET pid = ? WHERE id = ?`, pid, id)
	return err
}

// ActiveBlockingCount returns how many pending or running jobs on a device
// would be lost by replacing its agent. Services do not count: the reconciler
// starts them again once the new agent connects. Ad-hoc jobs and tasks do.
func (s *Store) ActiveBlockingCount(deviceID string) (int, error) {
	var count int
	err := s.db.QueryRow(`
		SELECT COUNT(*) FROM agent_jobs
		WHERE device_id = ? AND status IN (?, ?) AND run_kind != 'service'`,
		deviceID, JobPending, JobRunning).Scan(&count)
	return count, err
}

// ActiveTaskStatus returns how many non-service jobs are pending or running on
// a device, along with their distinct non-empty script IDs.
func (s *Store) ActiveTaskStatus(deviceID string) (int, []string, error) {
	rows, err := s.db.Query(`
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
func (s *Store) MarkRunning(id string) error {
	_, err := s.db.Exec(`UPDATE agent_jobs SET status = ?, started_at = ? WHERE id = ?`, JobRunning, time.Now().UTC(), id)
	return err
}

// Resume reports how to pick up a job an agent says it still holds: the
// newest chunk stored, and whether the master is still waiting on the job.
// Only a missing row means the master is not waiting; any other error is
// returned so callers cannot mistake it for permission to forget a live job.
func (s *Store) Resume(deviceID, id string) (ackedSeq uint64, active bool, err error) {
	var status string
	err = s.db.QueryRow(`SELECT last_seq, status FROM agent_jobs WHERE id = ? AND device_id = ?`, id, deviceID).Scan(&ackedSeq, &status)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, false, nil
		}
		return 0, false, err
	}
	return ackedSeq, status == JobPending || status == JobRunning, nil
}

// AbandonMissingIDs marks a device's missing unfinished jobs as abandoned and
// returns their IDs so callers can broadcast updates.
func (s *Store) AbandonMissingIDs(deviceID string, held map[string]bool, reason string) ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM agent_jobs WHERE device_id = ? AND status IN (?, ?)`, deviceID, JobPending, JobRunning)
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
		if err := s.Abandon(id, reason); err != nil {
			return abandoned, err
		}
		abandoned = append(abandoned, id)
	}
	return abandoned, nil
}

// Abandon gives up on one unfinished job.
func (s *Store) Abandon(id, reason string) error {
	_, err := s.db.Exec(`
		UPDATE agent_jobs SET status = ?, error = ?, finished_at = ?
		WHERE id = ? AND status IN (?, ?)`,
		JobAbandoned, reason, time.Now().UTC(), id, JobPending, JobRunning)
	if err == nil {
		s.forgetPending(id)
	}
	return err
}

// Finish records a job's terminal result. stopped marks a job the user
// cancelled. A job that already reached a terminal state is left alone, so a
// late result cannot overwrite it.
func (s *Store) Finish(id string, exitCode int, errMsg string, stopped bool) error {
	status := JobFinished
	switch {
	case stopped:
		status = JobStopped
		errMsg = ""
	case errMsg != "" || exitCode != 0:
		status = JobFailed
	}
	_, err := s.db.Exec(`
		UPDATE agent_jobs SET status = ?, exit_code = ?, error = ?, finished_at = ?
		WHERE id = ? AND status IN (?, ?)`,
		status, exitCode, database.NullIfEmpty(errMsg), time.Now().UTC(), id, JobPending, JobRunning)
	if err == nil {
		s.forgetPending(id)
	}
	return err
}

// Delete removes a job and its logs.
func (s *Store) Delete(id string) error {
	if _, err := s.db.Exec(`DELETE FROM agent_jobs WHERE id = ?`, id); err != nil {
		return err
	}
	s.forgetPending(id)
	return s.removeLogs([]string{id})
}
