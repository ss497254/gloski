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

func TestDueCronCatchesUpMissedMinute(t *testing.T) {
	// The master was down over 03:00; the first tick afterwards must still
	// fire the daily run, but must not fire it twice.
	before := time.Date(2026, 11, 26, 2, 59, 30, 0, time.UTC)
	now := time.Date(2026, 11, 26, 3, 15, 20, 0, time.UTC)
	due, err := Due("0 3 * * *", &before, now)
	if err != nil || !due {
		t.Fatalf("missed daily run: due=%v err=%v", due, err)
	}
	marked := now
	due, err = Due("0 3 * * *", &marked, now.Add(10*time.Second))
	if err != nil || due {
		t.Fatalf("daily run fired twice: due=%v err=%v", due, err)
	}
}

func TestCronDialect(t *testing.T) {
	for _, minute := range []int{5, 20, 35, 50} {
		now := time.Date(2026, 11, 26, 12, minute, 0, 0, time.UTC)
		due, err := Due("5/15 * * * *", nil, now)
		if err != nil || !due {
			t.Errorf("5/15 at minute %d: due=%v err=%v", minute, due, err)
		}
	}
	offStep := time.Date(2026, 11, 26, 12, 6, 0, 0, time.UTC)
	if due, err := Due("5/15 * * * *", nil, offStep); err != nil || due {
		t.Fatalf("5/15 fired at minute 6: due=%v err=%v", due, err)
	}

	// Day-of-month and day-of-week are ANDed, not ORed.
	monday7 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)   // Monday
	monday14 := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC) // Monday
	if due, err := Due("0 0 7 * 1", nil, monday7); err != nil || !due {
		t.Fatalf("day 7 on Monday: due=%v err=%v", due, err)
	}
	if due, err := Due("0 0 7 * 1", nil, monday14); err != nil || due {
		t.Fatalf("day 14 on Monday matched dom=7: due=%v err=%v", due, err)
	}
}

func TestScheduledAtDoesNotDrift(t *testing.T) {
	base := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	last := base
	for i := 1; i <= 5; i++ {
		// Each tick arrives a little late; the recorded time stays on cadence.
		now := base.Add(time.Duration(i)*10*time.Second + time.Duration(i)*200*time.Millisecond)
		due, err := Due("@every 10s", &last, now)
		if err != nil || !due {
			t.Fatalf("tick %d: due=%v err=%v", i, due, err)
		}
		last = ScheduledAt("@every 10s", &last, now)
		want := base.Add(time.Duration(i) * 10 * time.Second)
		if !last.Equal(want) {
			t.Fatalf("tick %d recorded %v, want %v", i, last, want)
		}
	}
}
