package master

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/scripts"
)

// errStaleRestart reports that restartTargetExpected's snapshot no longer
// matches the target (the job changed since the caller looked).
var errStaleRestart = errors.New("target changed since the snapshot was taken")

const (
	reconcileInterval     = 5 * time.Second
	serviceHealthyUptime  = 60 * time.Second
	serviceCrashLoopLimit = 5
	serviceMaxBackoff     = 60 * time.Second
	cancelRetryWindow     = 20 * time.Second
)

// serviceReconciler keeps managed service targets aligned with desired_state,
// applying restart policies, exponential backoff, and crash-loop protection.
type serviceReconciler struct {
	scripts      *scripts.Store
	registry     *fleet.Registry
	agentService *agentstream.Service
	stop         <-chan struct{}
	wakeCh       chan struct{}
	mu           sync.Mutex
	onChange     func(scriptID string)

	cancelMu   sync.Mutex
	cancelling map[string]time.Time
}

func (r *serviceReconciler) emitChange(scriptID string) {
	if r.onChange != nil {
		r.onChange(scriptID)
	}
}

func newServiceReconciler(scriptStore *scripts.Store, registry *fleet.Registry, agentService *agentstream.Service, stop <-chan struct{}) *serviceReconciler {
	return &serviceReconciler{
		scripts:      scriptStore,
		registry:     registry,
		agentService: agentService,
		stop:         stop,
		wakeCh:       make(chan struct{}, 1),
		cancelling:   make(map[string]time.Time),
	}
}

// Wake nudges the reconciler loop to re-evaluate desired service state now
// instead of at the next tick. It never blocks: the channel holds one token,
// so repeated wakes coalesce into a single prompt re-check.
func (r *serviceReconciler) Wake() {
	select {
	case r.wakeCh <- struct{}{}:
	default:
	}
}

// cancelJobOnce sends CancelJob for jobID unless a cancel was already sent
// within cancelRetryWindow, preventing duplicate stop_command runs while a
// service is gracefully shutting down. ctx carries the trace ID of the click
// that asked for it; the reconciler loop passes a background context.
func (r *serviceReconciler) cancelJobOnce(ctx context.Context, deviceID, jobID, reason string) {
	if jobID == "" {
		return
	}
	now := time.Now()
	r.cancelMu.Lock()
	if r.cancelling == nil {
		r.cancelling = make(map[string]time.Time)
	}
	if last, ok := r.cancelling[jobID]; ok && now.Sub(last) < cancelRetryWindow {
		r.cancelMu.Unlock()
		return
	}
	r.cancelling[jobID] = now
	r.cancelMu.Unlock()

	if err := r.agentService.CancelJob(ctx, deviceID, jobID, reason); err != nil {
		r.cancelMu.Lock()
		delete(r.cancelling, jobID)
		r.cancelMu.Unlock()
	}
}

// restartTarget records desired=running (resetting failure state) and
// restarts the active job if there is one. It is the one restart path used
// by the HTTP handler and by healthcheck failures. With an active job the
// target waits in TargetRestarting and the reconciler cancels the old job
// and launches its replacement; without one it launches straight away. It
// works while the device is offline: the cancel happens on reconnect.
func (r *serviceReconciler) restartTarget(ctx context.Context, scriptID, deviceID, reason string) error {
	return r.restartTargetExpected(ctx, scriptID, deviceID, reason, nil)
}

// restartTargetExpected is restartTarget with an optimistic guard for
// callers acting on a check result (the health runner): when expectedJobID
// is set and the target now points at a different job, the caller's
// snapshot is stale and nothing is changed.
func (r *serviceReconciler) restartTargetExpected(ctx context.Context, scriptID, deviceID, reason string, expectedJobID *string) error {
	target, err := r.scripts.GetTarget(scriptID, deviceID)
	if err != nil {
		return err
	}
	if expectedJobID != nil && target.CurrentJobID != *expectedJobID {
		return errStaleRestart
	}
	connected := r.agentService.Connected(deviceID)

	activeJob := false
	if target.CurrentJobID != "" {
		if job, jobErr := r.agentService.GetJob(target.CurrentJobID); jobErr == nil &&
			(job.Status == jobs.JobPending || job.Status == jobs.JobRunning) {
			activeJob = true
			if connected {
				r.cancelJobOnce(ctx, deviceID, job.ID, reason)
			}
		}
	}

	if err := r.scripts.SetTargetDesiredState(scriptID, deviceID, scripts.DesiredRunning, true); err != nil {
		return err
	}
	if activeJob {
		// Keep CurrentJobID and wait in TargetRestarting until the old job exits.
		_ = r.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
			Status:        scripts.TargetRestarting,
			NextRestartAt: scripts.ClearTime(),
		})
	} else {
		_ = r.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
			Status:        scripts.TargetIdle,
			CurrentJobID:  scripts.StrPtr(""),
			NextRestartAt: scripts.ClearTime(),
		})
	}
	r.Wake()
	return nil
}

func (r *serviceReconciler) handleJobFinish(jobID string) {
	r.cancelMu.Lock()
	delete(r.cancelling, jobID)
	r.cancelMu.Unlock()

	if job, err := r.agentService.GetJob(jobID); err == nil && job.ScriptID != "" && job.RunKind != "service" {
		if target, tErr := r.scripts.GetTarget(job.ScriptID, job.DeviceID); tErr == nil && target.CurrentJobID == job.ID {
			lastStatus := job.Status
			lastErr := job.Error
			_ = r.scripts.UpdateTargetRuntime(job.ScriptID, job.DeviceID, scripts.TargetPatch{
				Status:     scripts.TargetIdle,
				LastStatus: &lastStatus,
				LastError:  &lastErr,
			})
			r.emitChange(job.ScriptID)
		}
	}
	r.Wake()
}

func (r *serviceReconciler) loop() {
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.stop:
			return
		case <-r.wakeCh:
			r.reconcile(time.Now().UTC())
		case <-ticker.C:
			r.reconcile(time.Now().UTC())
		}
	}
}

func (r *serviceReconciler) reconcile(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()

	items, err := r.scripts.ListServiceTargets()
	if err != nil {
		logger.Warn("reconciler: failed to list service targets: %v", err)
		return
	}
	// Fetch every target's current job in one query instead of one GetJob
	// per target per pass.
	var jobIDs []string
	for _, item := range items {
		if item.Target.CurrentJobID != "" {
			jobIDs = append(jobIDs, item.Target.CurrentJobID)
		}
	}
	jobsByID, err := r.agentService.GetJobs(jobIDs)
	if err != nil {
		logger.Warn("reconciler: failed to load current jobs: %v", err)
		return
	}
	for _, item := range items {
		var currentJob *jobs.Job
		if item.Target.CurrentJobID != "" {
			if job, ok := jobsByID[item.Target.CurrentJobID]; ok {
				currentJob = &job
			}
		}
		r.reconcileTarget(now, item.Script, item.Target, currentJob)
	}
}

func (r *serviceReconciler) reconcileTarget(now time.Time, script scripts.Script, target scripts.Target, currentJob *jobs.Job) {
	if !script.Enabled || target.DesiredState == scripts.DesiredStopped {
		if !script.Enabled && target.DesiredState == scripts.DesiredRunning {
			_ = r.scripts.SetTargetDesiredState(script.ID, target.DeviceID, scripts.DesiredStopped, false)
		}
		r.reconcileStopped(script, target)
		return
	}

	if !r.agentService.Connected(target.DeviceID) {
		return
	}

	if target.CurrentJobID != "" {
		job := currentJob
		if job == nil {
			// The target still points at a job we can no longer see. The
			// process may be alive (its row was deleted by hand), so starting
			// a replacement would run the service twice. Leave it alone and
			// say why in the log; an explicit restart is the repair.
			logger.Warn("reconciler: service %s on %s points at missing job %s: %v", script.ID, target.DeviceID, target.CurrentJobID, jobs.ErrJobNotFound)
			return
		}
		if job.Status == jobs.JobPending || job.Status == jobs.JobRunning {
			// If a restart is in progress, keep waiting for the old job to
			// exit instead of flipping status back to running or starting a
			// duplicate process.
			if target.Status == scripts.TargetRestarting {
				r.cancelJobOnce(context.Background(), target.DeviceID, job.ID, "service restarted")
				return
			}
			if target.Status != scripts.TargetRunning {
				_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
					Status:        scripts.TargetRunning,
					NextRestartAt: scripts.ClearTime(),
				})
			}
			return
		}

		// The job died with its agent (the agent lost the master, was replaced
		// or crashed), not by the service's own exit. Start it again at once,
		// whatever the restart policy, without counting a failure.
		if job.Status == jobs.JobAbandoned && target.Status == scripts.TargetRunning {
			logger.Info("reconciler: restarting service %s on %s after its agent exited (%s)", script.ID, target.DeviceID, job.Error)
			r.launchService(now, script, target)
			return
		}

		// Old job finished while waiting for a restart -> launch replacement now.
		if target.Status == scripts.TargetRestarting {
			r.launchService(now, script, target)
			return
		}

		// The running job just ended; decide whether to stop, back off, or
		// mark crash-loop before launching any replacement.
		if target.Status == scripts.TargetRunning {
			r.handleEndedServiceJob(now, script, target, job)
			return
		}
	}

	if target.Status == scripts.TargetBackoff && target.NextRestartAt != nil && now.Before(*target.NextRestartAt) {
		return
	}

	r.launchService(now, script, target)
}

func (r *serviceReconciler) reconcileStopped(script scripts.Script, target scripts.Target) {
	if target.CurrentJobID != "" {
		if job, err := r.agentService.GetJob(target.CurrentJobID); err == nil &&
			(job.Status == jobs.JobPending || job.Status == jobs.JobRunning) &&
			r.agentService.Connected(target.DeviceID) {
			r.cancelJobOnce(context.Background(), target.DeviceID, job.ID, "service stopped")
			return
		}
	}
	if target.Status != scripts.TargetStopped && target.Status != scripts.TargetCrashLoop && target.Status != scripts.TargetIdle {
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
			Status:        scripts.TargetStopped,
			NextRestartAt: scripts.ClearTime(),
		})
		r.emitChange(script.ID)
	}
}

func (r *serviceReconciler) handleEndedServiceJob(now time.Time, script scripts.Script, target scripts.Target, job *jobs.Job) {
	uptime := job.FinishedAt.Sub(job.StartedAt)
	if job.StartedAt.IsZero() || job.FinishedAt.IsZero() {
		uptime = 0
	}

	cleanExit := job.Status == jobs.JobFinished && job.ExitCode == 0
	shouldRestart := script.RestartPolicy == scripts.RestartAlways ||
		(script.RestartPolicy == scripts.RestartOnFailure && !cleanExit)

	if !shouldRestart {
		_ = r.scripts.SetTargetDesiredState(script.ID, target.DeviceID, scripts.DesiredStopped, false)
		lastStatus := job.Status
		lastErr := job.Error
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
			Status:        scripts.TargetStopped,
			NextRestartAt: scripts.ClearTime(),
			LastStatus:    &lastStatus,
			LastError:     &lastErr,
		})
		r.emitChange(script.ID)
		return
	}

	failures := 0
	if uptime < serviceHealthyUptime {
		failures = target.ConsecutiveFailures + 1
	}
	lastStatus := job.Status
	lastErr := job.Error
	if failures >= serviceCrashLoopLimit {
		_ = r.scripts.SetTargetDesiredState(script.ID, target.DeviceID, scripts.DesiredStopped, false)
		crashMsg := "crash loop: stopped after consecutive rapid failures"
		if job.Error != "" {
			crashMsg += " (" + job.Error + ")"
		}
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
			Status:              scripts.TargetCrashLoop,
			ConsecutiveFailures: &failures,
			NextRestartAt:       scripts.ClearTime(),
			LastStatus:          &lastStatus,
			LastError:           &crashMsg,
		})
		r.emitChange(script.ID)
		return
	}

	backoff := time.Second
	if failures > 1 {
		backoff = time.Second << min(failures-1, 6)
	}
	if backoff > serviceMaxBackoff {
		backoff = serviceMaxBackoff
	}
	next := now.Add(backoff)
	_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
		Status:              scripts.TargetBackoff,
		ConsecutiveFailures: &failures,
		NextRestartAt:       scripts.TimePtr(&next),
		LastStatus:          &lastStatus,
		LastError:           &lastErr,
	})
	r.emitChange(script.ID)
}

func (r *serviceReconciler) launchService(now time.Time, script scripts.Script, target scripts.Target) {
	cmd, cwd := scripts.EffectiveCommand(script, &target)
	job, err := r.agentService.RunJobWithOptions(context.Background(), target.DeviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:    script.ID,
		RunKind:     "service",
		StopCommand: script.StopCommand,
	})
	if err != nil {
		failures := target.ConsecutiveFailures + 1
		next := now.Add(5 * time.Second)
		errMsg := err.Error()
		_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
			Status:              scripts.TargetBackoff,
			ConsecutiveFailures: &failures,
			NextRestartAt:       scripts.TimePtr(&next),
			LastError:           &errMsg,
		})
		r.emitChange(script.ID)
		return
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	_ = r.scripts.UpdateTargetRuntime(script.ID, target.DeviceID, scripts.TargetPatch{
		Status:        scripts.TargetRunning,
		CurrentJobID:  &jobID,
		NextRestartAt: scripts.ClearTime(),
		LastRunAt:     &now,
		LastStatus:    &lastStatus,
		LastError:     scripts.StrPtr(""),
	})
	r.emitChange(script.ID)
}
