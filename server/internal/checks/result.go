// Package checks is the result model for saved checks. A result keeps facts
// (what the command said) separate from the verdict (what it means), and knows
// the difference between "not applicable", "never ran" and "old result".
package checks

import (
	"time"
)

// Status is a check's verdict. Skipped and unknown are not failures.
type Status string

const (
	StatusOK       Status = "ok"
	StatusWarning  Status = "warning"
	StatusCritical Status = "critical"
	StatusSkipped  Status = "skipped"
	StatusUnknown  Status = "unknown"
)

// Detail is one ordered key/value line from a check's output.
type Detail struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// Result is one run of one check on one device.
type Result struct {
	CheckID    string    `json:"check_id"`
	DeviceID   string    `json:"device_id"`
	Status     Status    `json:"status"`
	Summary    string    `json:"summary"`
	Details    []Detail  `json:"details,omitempty"`
	RanAt      time.Time `json:"ran_at"`
	DurationMS int64     `json:"duration_ms"`
	Stale      bool      `json:"stale"`

	// Interval is the check's schedule. Readers use it to recompute Stale
	// against the current time; a stored boolean would go stale itself.
	Interval time.Duration `json:"-"`
}

// StaleAt reports whether the result is older than twice its schedule. A
// result with no known schedule is never called stale: there is no basis for
// the claim.
func (r Result) StaleAt(now time.Time) bool {
	return r.Interval > 0 && now.Sub(r.RanAt) > 2*r.Interval
}

// RefreshStale recomputes the serialized verdict against now.
func (r *Result) RefreshStale(now time.Time) {
	r.Stale = r.StaleAt(now)
}
