package scripts

import (
	"testing"
	"time"
)

func TestValidateSchedule(t *testing.T) {
	valid := []string{"", "10s", "5m", "1h", "*/5 * * * *", "0 3 * * 1-5", "@hourly", "@daily", "@every 30s"}
	for _, spec := range valid {
		if err := ValidateSchedule(spec); err != nil {
			t.Errorf("ValidateSchedule(%q) unexpected error: %v", spec, err)
		}
	}

	invalid := []string{"5s", "bad", "* * *", "60 * * * *", "0 25 * * *", "0 0 * * 1-8", "0/0 * * * *"}
	for _, spec := range invalid {
		if err := ValidateSchedule(spec); err == nil {
			t.Errorf("ValidateSchedule(%q) expected error", spec)
		}
	}
}

func TestDueDuration(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	due, err := Due("5m", nil, now)
	if err != nil || !due {
		t.Fatalf("first duration run: due=%v err=%v", due, err)
	}

	recent := now.Add(-2 * time.Minute)
	due, err = Due("5m", &recent, now)
	if err != nil || due {
		t.Fatalf("too soon: due=%v err=%v", due, err)
	}

	elapsed := now.Add(-5 * time.Minute)
	due, err = Due("5m", &elapsed, now)
	if err != nil || !due {
		t.Fatalf("after 5m: due=%v err=%v", due, err)
	}
}

func TestDueCron(t *testing.T) {
	now := time.Date(2026, 11, 26, 3, 15, 20, 0, time.UTC) // Thursday
	due, err := Due("15 3 * * 4", nil, now)
	if err != nil || !due {
		t.Fatalf("expected cron match: due=%v err=%v", due, err)
	}

	sameMinute := time.Date(2026, 11, 26, 3, 15, 0, 0, time.UTC)
	due, err = Due("15 3 * * 4", &sameMinute, now)
	if err != nil || due {
		t.Fatalf("expected not to fire twice in same minute: due=%v err=%v", due, err)
	}

	wrongDay := time.Date(2026, 11, 27, 3, 15, 0, 0, time.UTC)
	due, err = Due("15 3 * * 4", &sameMinute, wrongDay)
	if err != nil || due {
		t.Fatalf("expected Friday not to match dow=4: due=%v err=%v", due, err)
	}
}
