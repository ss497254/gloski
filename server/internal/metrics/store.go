// Package metrics stores a bounded 1-hour window of device metrics on the
// master. Samples are written from the heartbeat path, at most once per sample
// interval, and expired rows are pruned on write and during maintenance.
package metrics

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

const (
	// SampleInterval is the shortest gap between two persisted samples of one
	// device. Heartbeats may arrive every 2s during live viewing; only one in
	// every few is persisted.
	SampleInterval = 10 * time.Second

	// MaxRetention is the longest window of metric history kept by the master.
	// Samples older than this are deleted on write and during maintenance.
	MaxRetention = time.Hour

	defaultRange = MaxRetention
	defaultLimit = 10000

	// MaxHistoryLimit is the largest number of samples a history query may
	// request. The HTTP handler rejects anything above it.
	MaxHistoryLimit = 20000
)

// Sample is one metric value for one device at one instant.
type Sample struct {
	DeviceID string    `json:"device_id"`
	Metric   string    `json:"metric"`
	TS       time.Time `json:"ts"`
	Value    float64   `json:"value"`
}

// Store persists metric samples in the master database.
type Store struct {
	db *sql.DB

	// mu guards last and makes the check-then-insert atomic across overlapping
	// heartbeat handlers, for example when an agent reconnects while its old
	// stream is still winding down.
	mu sync.Mutex
	// last is when each (device, metric) was last written. It lives in memory
	// so the heartbeat path does not query the table to throttle itself; after
	// a master restart the first sample may land early, which only adds one
	// point to a chart.
	last map[string]time.Time
}

// NewStore creates a metric history store backed by the master database.
func NewStore(db *database.Database) *Store {
	return &Store{db: db.DB(), last: make(map[string]time.Time)}
}

// dayKey is the UTC day a sample belongs to. It is stored explicitly because
// the driver writes time.Time in a format SQLite's date() cannot parse.
func dayKey(ts time.Time) string {
	return ts.UTC().Format("2006-01-02")
}

func lastKey(deviceID, metric string) string {
	return deviceID + "\x00" + metric
}

// Record saves the samples that are due for a device. Each (device, metric)
// is throttled independently: a metric that first appears mid-interval must
// not be dropped just because its peers were sampled a moment earlier. It
// returns whether anything was written.
func (s *Store) Record(ctx context.Context, deviceID string, ts time.Time, samples []Sample) (bool, error) {
	if len(samples) == 0 || deviceID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ts = ts.UTC()
	cutoff := ts.Add(-SampleInterval)

	due := make([]Sample, 0, len(samples))
	seen := make(map[string]bool, len(samples)) // dedupes within one batch
	for _, sample := range samples {
		if sample.Metric == "" || seen[sample.Metric] {
			continue
		}
		seen[sample.Metric] = true
		if last, ok := s.last[lastKey(deviceID, sample.Metric)]; ok && last.After(cutoff) {
			continue
		}
		due = append(due, sample)
	}
	if len(due) == 0 {
		return false, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO metric_samples (device_id, metric, ts, day, value) VALUES (?, ?, ?, ?, ?)`)
	if err != nil {
		return false, err
	}
	defer stmt.Close()

	for _, sample := range due {
		if _, err := stmt.ExecContext(ctx, deviceID, sample.Metric, ts, dayKey(ts), sample.Value); err != nil {
			return false, err
		}
	}
	if err := stmt.Close(); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM metric_samples WHERE device_id = ? AND ts < ?`, deviceID, ts.Add(-MaxRetention)); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	for _, sample := range due {
		s.last[lastKey(deviceID, sample.Metric)] = ts
	}
	return true, nil
}

// History returns samples in chronological order, ready for a chart. An empty
// metric returns every metric for the device. The range is capped to
// MaxRetention and the row count is bounded.
func (s *Store) History(ctx context.Context, deviceID, metric string, within time.Duration, limit int) ([]Sample, error) {
	if within <= 0 || within > MaxRetention {
		within = defaultRange
	}
	if limit <= 0 || limit > MaxHistoryLimit {
		limit = defaultLimit
	}
	since := time.Now().UTC().Add(-within)

	query := `
		SELECT device_id, metric, ts, value FROM metric_samples
		WHERE device_id = ? AND ts >= ?`
	args := []interface{}{deviceID, since}
	if metric != "" {
		query += " AND metric = ?"
		args = append(args, metric)
	}
	// Take the newest rows, then reverse in Go. Ordering oldest-first with a
	// LIMIT would return the start of a long history and leave charts stale.
	query += " ORDER BY ts DESC, metric DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	samples := []Sample{}
	for rows.Next() {
		var sample Sample
		if err := rows.Scan(&sample.DeviceID, &sample.Metric, &sample.TS, &sample.Value); err != nil {
			return nil, err
		}
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, j := 0, len(samples)-1; i < j; i, j = i+1, j-1 {
		samples[i], samples[j] = samples[j], samples[i]
	}
	return samples, nil
}

// Thin deletes metric samples older than MaxRetention across all devices
// (including offline or removed ones).
func (s *Store) Thin(ctx context.Context, now time.Time) (int64, error) {
	cutoff := now.UTC().Add(-MaxRetention)
	expired, err := s.db.ExecContext(ctx, `DELETE FROM metric_samples WHERE ts < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	return expired.RowsAffected()
}
