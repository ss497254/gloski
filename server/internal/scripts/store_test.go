package scripts

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

func openTestDB(t *testing.T) *database.Database {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.DB().Exec(`
		INSERT INTO devices (id, name, url, token, created_at, updated_at)
		VALUES ('dev-1', 'alpha', 'grpc://agent', 'tok-1', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		       ('dev-2', 'beta', 'grpc://agent', 'tok-2', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestStoreCRUDAndTargets(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)

	created, err := store.Create(SaveInput{
		Name:          "web-app",
		Kind:          KindService,
		Command:       "python3 -m http.server 8080",
		StopCommand:   "kill -TERM $(cat /tmp/app.pid) || true",
		Enabled:       true,
		RestartPolicy: RestartAlways,
		DeviceIDs:     []string{"dev-1", "dev-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created.Targets) != 2 {
		t.Fatalf("targets = %d, want 2", len(created.Targets))
	}

	if err := store.SetTargetDesiredState(created.ID, "dev-1", DesiredRunning, true); err != nil {
		t.Fatal(err)
	}
	svcTargets, err := store.ListServiceTargets()
	if err != nil {
		t.Fatal(err)
	}
	if len(svcTargets) != 2 {
		t.Fatalf("service targets = %d, want 2", len(svcTargets))
	}

	updated, err := store.Update(created.ID, SaveInput{
		Name:          "web-app-v2",
		Kind:          KindService,
		Command:       "caddy run",
		Enabled:       true,
		RestartPolicy: RestartOnFailure,
		DeviceIDs:     []string{"dev-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Targets) != 1 || updated.Targets[0].DeviceID != "dev-1" {
		t.Fatalf("unexpected targets after sync: %+v", updated.Targets)
	}
	if updated.Targets[0].DesiredState != DesiredRunning {
		t.Fatalf("desired_state was reset on update: got %s", updated.Targets[0].DesiredState)
	}

	now := time.Now().UTC()
	jobID := "job-123"
	if err := store.UpdateTargetRuntime(created.ID, "dev-1", TargetPatch{
		Status:       TargetRunning,
		CurrentJobID: &jobID,
		LastRunAt:    &now,
	}); err != nil {
		t.Fatal(err)
	}
	target, err := store.GetTarget(created.ID, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if target.Status != TargetRunning || target.CurrentJobID != jobID {
		t.Fatalf("unexpected target runtime: %+v", target)
	}

	if err := store.Delete(created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(created.ID); err != ErrScriptNotFound {
		t.Fatalf("expected ErrScriptNotFound, got %v", err)
	}
}

func TestHealthcheckFieldsRoundTripAndValidation(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)

	sc, err := store.Create(SaveInput{
		Name:                   "monitored",
		Kind:                   KindService,
		Command:                "exec sleep 300",
		Enabled:                true,
		RestartPolicy:          RestartOnFailure,
		HealthcheckCommand:     "test -f /tmp/app-ok",
		HealthcheckIntervalSec: 30,
		HealthcheckFailures:    2,
		DeviceIDs:              []string{"dev-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.HealthcheckCommand != "test -f /tmp/app-ok" || got.HealthcheckIntervalSec != 30 || got.HealthcheckFailures != 2 {
		t.Fatalf("healthcheck fields did not round-trip: %+v", got)
	}
	if d := EffectiveHealthcheckInterval(*got); d != 30*time.Second {
		t.Fatalf("effective interval = %v, want 30s", d)
	}
	if n := EffectiveHealthcheckThreshold(*got); n != 2 {
		t.Fatalf("effective threshold = %d, want 2", n)
	}

	// Tasks never keep healthcheck fields.
	task, err := store.Create(SaveInput{
		Name:                   "plain-task",
		Kind:                   KindTask,
		Command:                "echo ok",
		HealthcheckCommand:     "true",
		HealthcheckIntervalSec: 30,
		HealthcheckFailures:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if task.HealthcheckCommand != "" || task.HealthcheckIntervalSec != 0 || task.HealthcheckFailures != 0 {
		t.Fatalf("task kept healthcheck fields: %+v", task)
	}

	// Defaults apply to a service with zeros.
	if d := EffectiveHealthcheckInterval(Script{}); d != DefaultHealthcheckIntervalSec*time.Second {
		t.Fatalf("default interval = %v", d)
	}
	if n := EffectiveHealthcheckThreshold(Script{}); n != DefaultHealthcheckFailures {
		t.Fatalf("default threshold = %d", n)
	}

	if _, err := store.Create(SaveInput{
		Name:                   "bad-interval",
		Kind:                   KindService,
		Command:                "exec sleep 1",
		HealthcheckCommand:     "true",
		HealthcheckIntervalSec: 5,
	}); err == nil {
		t.Fatal("expected error for healthcheck interval below the minimum")
	}
	if _, err := store.Create(SaveInput{
		Name:                "bad-failures",
		Kind:                KindService,
		Command:             "exec sleep 1",
		HealthcheckCommand:  "true",
		HealthcheckFailures: -1,
	}); err == nil {
		t.Fatal("expected error for negative healthcheck failures")
	}

	// Runtime health state patches round-trip on the target.
	now := time.Now().UTC()
	failures := 2
	reason := "disk 94% full"
	if err := store.UpdateTargetRuntime(sc.ID, "dev-1", TargetPatch{
		LastHealthAt:   &now,
		HealthFailures: &failures,
		HealthError:    &reason,
	}); err != nil {
		t.Fatal(err)
	}
	target, err := store.GetTarget(sc.ID, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if target.LastHealthAt == nil || !target.LastHealthAt.Equal(now) || target.HealthFailures != 2 || target.HealthError != reason {
		t.Fatalf("health runtime did not round-trip: %+v", target)
	}

	// A manual start/restart (desired-state reset) clears health failures
	// too, so a fresh instance is not restarted by stale counts.
	if err := store.SetTargetDesiredState(sc.ID, "dev-1", DesiredRunning, true); err != nil {
		t.Fatal(err)
	}
	target, err = store.GetTarget(sc.ID, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if target.HealthFailures != 0 || target.HealthError != "" || target.LastHealthAt != nil {
		t.Fatalf("desired-state reset kept health state: %+v", target)
	}
}

func TestTargetOverridesAndEffectiveCommand(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)

	sc, err := store.Create(SaveInput{
		Name:      "worker",
		Kind:      KindService,
		Command:   "./run --workers 4",
		CWD:       "/opt/app",
		DeviceIDs: []string{"dev-1", "dev-2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateTargetOverrides(sc.ID, "dev-2", "./run --workers 2", "/srv/app"); err != nil {
		t.Fatal(err)
	}

	t1, err := store.GetTarget(sc.ID, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	t2, err := store.GetTarget(sc.ID, "dev-2")
	if err != nil {
		t.Fatal(err)
	}
	c1, d1 := EffectiveCommand(*sc, t1)
	c2, d2 := EffectiveCommand(*sc, t2)
	if c1 != "./run --workers 4" || d1 != "/opt/app" {
		t.Fatalf("dev-1 effective command = (%q, %q)", c1, d1)
	}
	if c2 != "./run --workers 2" || d2 != "/srv/app" {
		t.Fatalf("dev-2 effective command = (%q, %q)", c2, d2)
	}
}

func TestScriptGuardsAndParams(t *testing.T) {
	db := openTestDB(t)
	store := NewStore(db)

	// Invalid param name or scheduled required param without default must fail.
	if _, err := store.Create(SaveInput{
		Name:    "bad-param",
		Kind:    KindTask,
		Command: "echo ok",
		Params:  []ScriptParam{{Name: "lower"}},
	}); err == nil {
		t.Fatal("expected error for lowercase param name")
	}
	if _, err := store.Create(SaveInput{
		Name:     "sched-req",
		Kind:     KindTask,
		Command:  "echo ok",
		Schedule: "5m",
		Params:   []ScriptParam{{Name: "PKG", Required: true}},
	}); err == nil {
		t.Fatal("expected error for scheduled script with required param lacking default")
	}
	if _, err := store.Create(SaveInput{
		Name:       "bad-timeout",
		Kind:       KindTask,
		Command:    "echo ok",
		TimeoutSec: 1 << 32,
	}); err == nil {
		t.Fatal("expected error for timeout_sec exceeding MaxInt32")
	}

	sc, err := store.Create(SaveInput{
		Name:             "apt-upgrade",
		Kind:             KindTask,
		Command:          "echo $GLOSKI_PARAM_PKG",
		TimeoutSec:       120,
		ConfirmBeforeRun: true,
		Exclusive:        true,
		Params: []ScriptParam{
			{Name: "PKG", Label: "Package", Default: "curl", Required: true},
			{Name: "FLAGS", Label: "Flags"},
		},
		DeviceIDs: []string{"dev-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sc.TimeoutSec != 120 || !sc.ConfirmBeforeRun || !sc.Exclusive || len(sc.Params) != 2 {
		t.Fatalf("unexpected persisted guards/params: %+v", sc)
	}

	env, err := ResolveParamEnv(sc.Params, map[string]string{"PKG": "htop", "IGNORED": "x"})
	if err != nil {
		t.Fatal(err)
	}
	if env["GLOSKI_PARAM_PKG"] != "htop" {
		t.Fatalf("env = %+v, want GLOSKI_PARAM_PKG=htop", env)
	}
	if _, exists := env["GLOSKI_PARAM_IGNORED"]; exists {
		t.Fatalf("unexpected undeclared param in env: %+v", env)
	}

	envDefault, err := ResolveParamEnv(sc.Params, nil)
	if err != nil || envDefault["GLOSKI_PARAM_PKG"] != "curl" {
		t.Fatalf("expected default param curl, got %+v (%v)", envDefault, err)
	}

	if _, err := ResolveParamEnv(sc.Params, map[string]string{"PKG": ""}); err == nil {
		t.Fatal("expected error when required parameter is explicitly empty")
	}

	excl, err := store.AnyExclusive([]string{sc.ID})
	if err != nil || !excl {
		t.Fatalf("AnyExclusive = %v (%v), want true", excl, err)
	}
}
