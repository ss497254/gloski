package master

import (
	"context"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/fleet"
)

func TestInstallReleasesBusyAfterPanic(t *testing.T) {
	state := &deviceState{busy: true}
	l := &lifecycle{
		tower:  &Tower{ctx: context.Background(), cfg: &config.Config{}},
		states: map[string]*deviceState{"d1": state},
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected the install to panic")
			}
		}()
		// No tailnet client makes deploymentTarget panic. The lifecycle's
		// defer must still release the device for a later repair attempt.
		_, _ = l.install(&fleet.Deployment{ID: "d1"}, false, false)
	}()
	if state.busy {
		t.Fatal("busy flag stayed set after a recovered panic")
	}
	if state.nextTry.IsZero() {
		t.Fatal("no backoff was set after a recovered panic")
	}
}

func TestLifecycleRetriesFirstInstallThatNeverEnrolled(t *testing.T) {
	tower := newRoutesTower(t)
	dep := fleet.Deployment{
		ID:      "no-enroll",
		Name:    "no-enroll",
		Host:    "127.0.0.1",
		User:    "root",
		SSHPort: 1, // nothing listens here; the install fails quickly
		Status:  fleet.DeployFailed,
	}
	if err := tower.fleetSvc.CreateDeployment(&dep); err != nil {
		t.Fatal(err)
	}
	l := newLifecycle(tower)
	start := time.Now().UTC()
	l.tick(start)                         // grace period begins
	l.tick(start.Add(2 * lifecycleGrace)) // now eligible for a repair

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		l.mu.Lock()
		state := l.states[dep.ID]
		attempted := state != nil && state.failures > 0
		l.mu.Unlock()
		if attempted {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("a first install with no device ID was never retried")
}

func TestLifecycleDecide(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	t.Run("a healthy agent is left alone and clears history", func(t *testing.T) {
		state := &deviceState{failures: 3, nextTry: start.Add(time.Hour), offlineSince: start}
		if reason := state.decide(start, true, false, true); reason != "" {
			t.Fatalf("decide() = %q", reason)
		}
		if state.failures != 0 || !state.nextTry.IsZero() || !state.offlineSince.IsZero() {
			t.Fatalf("state not reset: %+v", state)
		}
	})

	t.Run("a disconnected agent gets a grace period first", func(t *testing.T) {
		state := &deviceState{}
		if reason := state.decide(start, false, false, true); reason != "" {
			t.Fatal("acted the moment the agent dropped")
		}
		if reason := state.decide(start.Add(lifecycleGrace-time.Second), false, false, true); reason != "" {
			t.Fatal("acted inside the grace period")
		}
		if reason := state.decide(start.Add(lifecycleGrace), false, false, true); reason == "" {
			t.Fatal("did not act after the grace period")
		}
		if reason := state.decide(start.Add(2*lifecycleGrace), false, false, true); reason != "" {
			t.Fatal("started a second install while one was running")
		}
	})

	t.Run("backoff is respected", func(t *testing.T) {
		state := &deviceState{offlineSince: start, nextTry: start.Add(10 * time.Minute)}
		if reason := state.decide(start.Add(5*time.Minute), false, false, true); reason != "" {
			t.Fatal("acted before the next allowed attempt")
		}
		if reason := state.decide(start.Add(10*time.Minute), false, false, true); reason == "" {
			t.Fatal("did not act once the backoff ended")
		}
	})

	t.Run("an outdated agent is replaced only when idle", func(t *testing.T) {
		state := &deviceState{}
		if reason := state.decide(start, true, true, false); reason != "" {
			t.Fatal("replaced an agent that has running jobs")
		}
		if reason := state.decide(start, true, true, true); reason == "" {
			t.Fatal("did not replace an idle outdated agent")
		}
	})
}
