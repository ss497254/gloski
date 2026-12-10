package checks

import (
	"testing"
	"time"
)

func TestStale(t *testing.T) {
	now := time.Now()
	interval := time.Minute
	makeResult := func(ranAt time.Time) Result {
		return Result{RanAt: ranAt, Interval: interval}
	}
	if makeResult(now.Add(-3*time.Minute)).StaleAt(now) != true {
		t.Fatal("a result older than twice the interval must be stale")
	}
	if makeResult(now.Add(-30 * time.Second)).StaleAt(now) {
		t.Fatal("a fresh result must not be stale")
	}
	if (Result{RanAt: now.Add(-time.Hour)}).StaleAt(now) {
		t.Fatal("a result with no known schedule cannot be called stale")
	}
}
