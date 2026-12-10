package master

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/scripts"
)

func seedHealthService(t *testing.T, tower *Tower, name, policy string, threshold int) (*scripts.Script, *fleet.Device) {
	t.Helper()
	dev := seedOfflineDevice(t, tower, name, "offline")
	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:                   name,
		Kind:                   scripts.KindService,
		Command:                "exec sleep 300",
		Enabled:                true,
		RestartPolicy:          policy,
		HealthcheckCommand:     "test -f /tmp/app-ok",
		HealthcheckIntervalSec: 10,
		HealthcheckFailures:    threshold,
		DeviceIDs:              []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	job, err := tower.agentService.Jobs().CreateRun(dev.ID, "exec sleep 300", "", sc.ID, "service")
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.agentService.Jobs().MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredRunning, false); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &job.ID,
	}); err != nil {
		t.Fatal(err)
	}
	return sc, dev
}

func healthRunnerWith(tower *Tower, result checks.Result) *serviceHealthRunner {
	runner := newServiceHealthRunner(tower.scriptStore, tower.agentService, tower.reconciler, make(chan struct{}))
	runner.runCheck = func(_ context.Context, _ string, _ checks.Definition) (checks.Result, error) {
		return result, nil
	}
	return runner
}

func TestHealthcheckFailuresRestartAtThreshold(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-restart", scripts.RestartOnFailure, 2)
	runner := healthRunnerWith(tower, checks.Result{Status: checks.StatusCritical, Summary: "port 8080 closed"})

	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)

	after1, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after1.HealthFailures != 1 || after1.HealthError != "port 8080 closed" || after1.LastHealthAt == nil {
		t.Fatalf("after first failure: %+v", after1)
	}
	if after1.Status != scripts.TargetRunning {
		t.Fatalf("service restarted below threshold: %+v", after1)
	}

	runner.checkTarget(*sc, *after1)

	after2, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after2.Status != scripts.TargetRestarting || after2.DesiredState != scripts.DesiredRunning {
		t.Fatalf("expected restarting at threshold, got %+v", after2)
	}
	if after2.HealthFailures != 0 {
		t.Fatalf("health counter not reset after restart: %+v", after2)
	}
	if after2.HealthError != "port 8080 closed" {
		t.Fatalf("last failure reason lost after restart: %+v", after2)
	}
	if after2.LastHealthAt == nil {
		t.Fatalf("last health check time lost after restart: %+v", after2)
	}
}

func TestHealthcheckNeverPolicyOnlyReports(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-never", scripts.RestartNever, 2)
	runner := healthRunnerWith(tower, checks.Result{Status: checks.StatusCritical, Summary: "disk 94% full"})

	for range 3 {
		target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
		if err != nil {
			t.Fatal(err)
		}
		runner.checkTarget(*sc, *target)
	}

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.HealthFailures != 3 || after.Status != scripts.TargetRunning {
		t.Fatalf("never policy must report without restarting: %+v", after)
	}
}

func TestHealthcheckOkResetsFailures(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-ok", scripts.RestartAlways, 3)

	failures := 2
	reason := "port 8080 closed"
	now := time.Now().UTC()
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		LastHealthAt:   &now,
		HealthFailures: &failures,
		HealthError:    &reason,
	}); err != nil {
		t.Fatal(err)
	}

	runner := healthRunnerWith(tower, checks.Result{Status: checks.StatusOK, Summary: "healthy"})
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.HealthFailures != 0 || after.HealthError != "" {
		t.Fatalf("ok check did not reset health state: %+v", after)
	}
}

func TestHealthcheckUnknownProbeIsSkippedNotCounted(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-old-agent", scripts.RestartAlways, 2)

	failures := 1
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{HealthFailures: &failures}); err != nil {
		t.Fatal(err)
	}

	runner := healthRunnerWith(tower, checks.Result{Status: checks.StatusUnknown, Summary: "unknown probe kind shell"})
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.HealthFailures != 1 || after.Status != scripts.TargetRunning {
		t.Fatalf("unknown probe counted as failure: %+v", after)
	}
	if after.LastHealthAt == nil {
		t.Fatalf("unknown probe did not stamp attempt time: %+v", after)
	}
	if after.HealthError != "healthcheck not supported by this agent" {
		t.Fatalf("unknown probe did not record its reason (UI would say health ok): %+v", after)
	}
}

func TestHealthcheckRunnerSkipsNotRunningAndNotDue(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-gated", scripts.RestartAlways, 2)

	var calls atomic.Int32
	runner := newServiceHealthRunner(tower.scriptStore, tower.agentService, tower.reconciler, make(chan struct{}))
	// The seeded device has no live stream; inject connectivity so the due
	// and status gates below are what actually stop the checks.
	runner.connected = func(string) bool { return true }
	runner.runCheck = func(_ context.Context, _ string, _ checks.Definition) (checks.Result, error) {
		calls.Add(1)
		return checks.Result{Status: checks.StatusCritical, Summary: "down"}, nil
	}

	// Not due: just checked, interval is 10s.
	now := time.Now().UTC()
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{LastHealthAt: &now}); err != nil {
		t.Fatal(err)
	}
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.maybeCheck(now, *sc, *target)

	// Not running: backing off, even though due.
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{Status: scripts.TargetBackoff}); err != nil {
		t.Fatal(err)
	}
	target, err = tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.maybeCheck(now.Add(time.Hour), *sc, *target)

	if got := calls.Load(); got != 0 {
		t.Fatalf("healthcheck ran %d times for gated targets, want 0", got)
	}
}

// A check result that lands after the user stopped the service must not
// resurrect it: the snapshot guard in checkTarget discards the result.
func TestHealthcheckStaleResultAfterStopDoesNotRestart(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-stale-stop", scripts.RestartAlways, 2)

	failures := 1
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{HealthFailures: &failures}); err != nil {
		t.Fatal(err)
	}

	runner := newServiceHealthRunner(tower.scriptStore, tower.agentService, tower.reconciler, make(chan struct{}))
	runner.runCheck = func(_ context.Context, _ string, _ checks.Definition) (checks.Result, error) {
		// The user stops the service while the check is in flight.
		_ = tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredStopped, false)
		_ = tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{Status: scripts.TargetStopped})
		return checks.Result{Status: checks.StatusCritical, Summary: "port 8080 closed"}, nil
	}
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.DesiredState != scripts.DesiredStopped || after.Status != scripts.TargetStopped {
		t.Fatalf("stale result acted on a stopped service: %+v", after)
	}
	if after.HealthFailures != 1 {
		t.Fatalf("stale result changed the failure count: %+v", after)
	}
}

// Same guard for a manual restart during the check: the result belongs to
// the old job, so it must not count against the new instance.
func TestHealthcheckStaleResultAfterJobChangeDoesNotRestart(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-stale-job", scripts.RestartAlways, 2)

	failures := 1
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{HealthFailures: &failures}); err != nil {
		t.Fatal(err)
	}

	runner := newServiceHealthRunner(tower.scriptStore, tower.agentService, tower.reconciler, make(chan struct{}))
	runner.runCheck = func(_ context.Context, _ string, _ checks.Definition) (checks.Result, error) {
		// A manual restart launches a new job while the check is in flight.
		newJob, err := tower.agentService.Jobs().CreateRun(dev.ID, "exec sleep 300", "", sc.ID, "service")
		if err == nil {
			_ = tower.agentService.Jobs().MarkRunning(newJob.ID)
			_ = tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
				Status:       scripts.TargetRunning,
				CurrentJobID: &newJob.ID,
			})
		}
		return checks.Result{Status: checks.StatusCritical, Summary: "port 8080 closed"}, nil
	}
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != scripts.TargetRunning || after.CurrentJobID == target.CurrentJobID {
		t.Fatalf("stale result disturbed the new instance: %+v", after)
	}
	if after.HealthFailures != 1 {
		t.Fatalf("stale result counted against the new instance: %+v", after)
	}
}

func TestRestartTargetExpectedRejectsStaleJob(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-expected", scripts.RestartAlways, 2)
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	wrong := "some-other-job"
	if err := tower.reconciler.restartTargetExpected(context.Background(), sc.ID, dev.ID, "healthcheck failed", &wrong); err == nil {
		t.Fatal("expected stale restart to be rejected")
	}
	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != target.Status || after.CurrentJobID != target.CurrentJobID {
		t.Fatalf("stale restart changed the target: %+v", after)
	}
	if err := tower.reconciler.restartTargetExpected(context.Background(), sc.ID, dev.ID, "healthcheck failed", &target.CurrentJobID); err != nil {
		t.Fatal(err)
	}
	after, err = tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != scripts.TargetRestarting {
		t.Fatalf("expected restarting with matching job, got %+v", after)
	}
}

func TestHealthcheckTransportErrorStampsReasonWithoutCounting(t *testing.T) {
	tower := newRoutesTower(t)
	sc, dev := seedHealthService(t, tower, "health-transport", scripts.RestartAlways, 2)
	failures := 1
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{HealthFailures: &failures}); err != nil {
		t.Fatal(err)
	}
	var changes atomic.Int32
	runner := newServiceHealthRunner(tower.scriptStore, tower.agentService, tower.reconciler, make(chan struct{}))
	runner.onChange = func(string) { changes.Add(1) }
	runner.runCheck = func(_ context.Context, _ string, _ checks.Definition) (checks.Result, error) {
		return checks.Result{}, context.DeadlineExceeded
	}
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	runner.checkTarget(*sc, *target)
	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.HealthFailures != 1 || after.Status != scripts.TargetRunning {
		t.Fatalf("transport error counted as health failure: %+v", after)
	}
	if after.LastHealthAt == nil || after.HealthError != "could not run healthcheck" {
		t.Fatalf("transport error did not stamp its reason: %+v", after)
	}
	if changes.Load() == 0 {
		t.Fatal("transport error did not emit a change")
	}
}
