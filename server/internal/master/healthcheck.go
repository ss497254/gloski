package master

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/scripts"
)

// serviceHealthRunner runs each running service's healthcheck script on its
// device (a shell probe over the existing check channel, so no job or log
// file per check) and restarts the service after repeated failures,
// depending on its restart policy. The healthcheck script itself decides
// healthy/unhealthy by exit code; this runner only counts and acts.
type serviceHealthRunner struct {
	scripts      *scripts.Store
	agentService *agentstream.Service
	reconciler   *serviceReconciler
	stop         <-chan struct{}
	onChange     func(scriptID string)

	// runCheck is agentService.Check in production; tests substitute it.
	runCheck func(ctx context.Context, deviceID string, definition checks.Definition) (checks.Result, error)
	// connected is agentService.Connected in production; tests substitute it
	// so the due gate can be exercised without a live agent stream.
	connected func(deviceID string) bool

	mu       sync.Mutex
	inflight map[string]bool
	// warnedUnknown tracks targets already told about an agent without the
	// shell probe, so the warning logs once per target, not every interval.
	warnedUnknown map[string]bool
}

func newServiceHealthRunner(scriptStore *scripts.Store, agentService *agentstream.Service, reconciler *serviceReconciler, stop <-chan struct{}) *serviceHealthRunner {
	return &serviceHealthRunner{
		scripts:       scriptStore,
		agentService:  agentService,
		reconciler:    reconciler,
		stop:          stop,
		runCheck:      agentService.Check,
		connected:     agentService.Connected,
		inflight:      make(map[string]bool),
		warnedUnknown: make(map[string]bool),
	}
}

func (r *serviceHealthRunner) emitChange(scriptID string) {
	if r.onChange != nil {
		r.onChange(scriptID)
	}
}

func (r *serviceHealthRunner) loop() {
	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.stop:
			return
		case <-ticker.C:
			r.tick(time.Now().UTC())
		}
	}
}

func (r *serviceHealthRunner) tick(now time.Time) {
	items, err := r.scripts.ListServiceTargets()
	if err != nil {
		logger.Warn("healthcheck: failed to list service targets: %v", err)
		return
	}
	for _, item := range items {
		r.maybeCheck(now, item.Script, item.Target)
	}
}

func (r *serviceHealthRunner) maybeCheck(now time.Time, script scripts.Script, target scripts.Target) {
	if !script.Enabled || strings.TrimSpace(script.HealthcheckCommand) == "" {
		return
	}
	if target.DesiredState != scripts.DesiredRunning || target.Status != scripts.TargetRunning {
		return
	}
	if !r.connected(target.DeviceID) {
		return
	}
	// Due from the later of the last check and the last launch: a fresh
	// instance gets a full interval to warm up instead of inheriting the
	// previous instance's check schedule.
	basis := target.LastRunAt
	if target.LastHealthAt != nil && (basis == nil || target.LastHealthAt.After(*basis)) {
		basis = target.LastHealthAt
	}
	if basis == nil {
		return
	}
	if now.Before(basis.Add(scripts.EffectiveHealthcheckInterval(script))) {
		return
	}

	key := script.ID + "|" + target.DeviceID
	r.mu.Lock()
	if r.inflight[key] {
		r.mu.Unlock()
		return
	}
	r.inflight[key] = true
	r.mu.Unlock()

	go routine.SafeWrap(func() {
		defer func() {
			r.mu.Lock()
			delete(r.inflight, key)
			r.mu.Unlock()
		}()
		r.checkTarget(script, target)
	})
}

func (r *serviceHealthRunner) checkTarget(script scripts.Script, target scripts.Target) {
	ctx := context.Background()
	result, err := r.runCheck(ctx, target.DeviceID, checks.Definition{
		Kind:    checks.ProbeShell,
		Target:  script.HealthcheckCommand,
		Timeout: scripts.HealthcheckTimeout,
	})
	now := time.Now().UTC()
	// Reload and verify this result still belongs to the instance that was
	// checked. If the user stopped or restarted the service during the
	// check, the result is stale: acting on it could resurrect a stopped
	// service or restart a fresh instance for the old one's failures.
	fresh, reloadErr := r.scripts.GetTarget(script.ID, target.DeviceID)
	if reloadErr == nil && (fresh.DesiredState != scripts.DesiredRunning ||
		fresh.Status != scripts.TargetRunning ||
		fresh.CurrentJobID != target.CurrentJobID) {
		return
	}
	if err != nil {
		// Transport trouble (device dropped mid-check): stamp the attempt
		// and say so, but do not count it as a health failure — the
		// reconciler handles a dead agent's jobs.
		logger.Warn("healthcheck: check failed to run for %s on %s: %v", script.ID, target.DeviceID, err)
		reason := "could not run healthcheck"
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{LastHealthAt: &now, HealthError: &reason})
		r.emitChange(script.ID)
		return
	}
	if reloadErr != nil {
		logger.Warn("healthcheck: reload target %s on %s: %v", script.ID, target.DeviceID, reloadErr)
		return
	}
	if result.Status == checks.StatusUnknown {
		// An agent build without the shell probe answers unknown. Skip
		// quietly (stamping the attempt) until the lifecycle loop replaces
		// it, instead of counting a healthy service as failing. Warn once
		// per target: an old agent only gets replaced when it is idle, so
		// this can legitimately repeat for a long time.
		key := script.ID + "|" + target.DeviceID
		r.mu.Lock()
		warned := r.warnedUnknown[key]
		r.warnedUnknown[key] = true
		r.mu.Unlock()
		if !warned {
			logger.Warn("healthcheck: %s on %s: %s", script.ID, target.DeviceID, result.Summary)
		}
		reason := "healthcheck not supported by this agent"
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{LastHealthAt: &now, HealthError: &reason})
		r.emitChange(script.ID)
		return
	}
	r.mu.Lock()
	delete(r.warnedUnknown, script.ID+"|"+target.DeviceID)
	r.mu.Unlock()

	if result.Status == checks.StatusOK || result.Status == checks.StatusSkipped {
		zero := 0
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
			LastHealthAt:   &now,
			HealthFailures: &zero,
			HealthError:    scripts.StrPtr(""),
		})
		r.emitChange(script.ID)
		return
	}

	reason := strings.TrimSpace(result.Summary)
	if reason == "" {
		reason = "healthcheck failed"
	}
	failures := fresh.HealthFailures + 1
	_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
		LastHealthAt:   &now,
		HealthFailures: &failures,
		HealthError:    &reason,
	})
	r.emitChange(script.ID)

	threshold := scripts.EffectiveHealthcheckThreshold(script)
	if failures < threshold || script.RestartPolicy == scripts.RestartNever {
		return
	}
	logger.Info("healthcheck: restarting %s on %s after %d failed checks: %s", script.ID, target.DeviceID, failures, reason)
	if r.reconciler == nil {
		logger.Warn("healthcheck: no reconciler to restart %s on %s", script.ID, target.DeviceID)
		return
	}
	expected := fresh.CurrentJobID
	if err := r.reconciler.restartTargetExpected(ctx, script.ID, target.DeviceID, "healthcheck failed", &expected); err != nil {
		logger.Warn("healthcheck: restart %s on %s: %v", script.ID, target.DeviceID, err)
		return
	}
	// The restart resets the failure state (including the reason); put the
	// reason back so the row shows why it restarted until the next check.
	zero := 0
	_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
		LastHealthAt:   &now,
		HealthFailures: &zero,
		HealthError:    &reason,
	})
	r.emitChange(script.ID)
}
