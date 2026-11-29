package master

import (
	"context"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/scripts"
)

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
	fleetSvc     *fleet.Registry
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

func newServiceReconciler(scriptStore *scripts.Store, fleetSvc *fleet.Registry, agentService *agentstream.Service, stop <-chan struct{}) *serviceReconciler {
	return &serviceReconciler{
		scripts:      scriptStore,
		fleetSvc:     fleetSvc,
		agentService: agentService,
		stop:         stop,
		wakeCh:       make(chan struct{}, 1),
		cancelling:   make(map[string]time.Time),
	}
}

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
	for _, item := range items {
		r.reconcileTarget(now, item.Script, item.Target)
	}
}

func (r *serviceReconciler) reconcileTarget(now time.Time, sc scripts.Script, target scripts.Target) {
	if !sc.Enabled || target.DesiredState == scripts.DesiredStopped {
		if !sc.Enabled && target.DesiredState == scripts.DesiredRunning {
			_ = r.scripts.SetTargetDesiredState(sc.ID, target.DeviceID, scripts.DesiredStopped, false)
		}
		r.reconcileStopped(sc, target)
		return
	}

	if !r.agentService.Connected(target.DeviceID) {
		return
	}

	if target.CurrentJobID != "" {
		job, err := r.agentService.GetJob(target.CurrentJobID)
		if err != nil {
			// The target still points at a job we can no longer see. The
			// process may be alive (its row was deleted by hand), so starting
			// a replacement would run the service twice. Leave it alone and
			// say why in the log; an explicit restart is the repair.
			logger.Warn("reconciler: service %s on %s points at missing job %s: %v", sc.ID, target.DeviceID, target.CurrentJobID, err)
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
				var nilTime *time.Time
				_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
					Status:        scripts.TargetRunning,
					NextRestartAt: &nilTime,
				})
			}
			return
		}

		// Old job finished while waiting for a restart -> launch replacement now.
		if target.Status == scripts.TargetRestarting {
			r.launchService(now, sc, target)
			return
		}

		// The running job just ended; decide whether to stop, back off, or
		// mark crash-loop before launching any replacement.
		if target.Status == scripts.TargetRunning {
			r.handleEndedServiceJob(now, sc, target, job)
			return
		}
	}

	if target.Status == scripts.TargetBackoff && target.NextRestartAt != nil && now.Before(*target.NextRestartAt) {
		return
	}

	r.launchService(now, sc, target)
}

func (r *serviceReconciler) reconcileStopped(sc scripts.Script, target scripts.Target) {
	if target.CurrentJobID != "" {
		if job, err := r.agentService.GetJob(target.CurrentJobID); err == nil &&
			(job.Status == jobs.JobPending || job.Status == jobs.JobRunning) &&
			r.agentService.Connected(target.DeviceID) {
			r.cancelJobOnce(context.Background(), target.DeviceID, job.ID, "service stopped")
			return
		}
	}
	if target.Status != scripts.TargetStopped && target.Status != scripts.TargetCrashLoop && target.Status != scripts.TargetIdle {
		var nilTime *time.Time
		_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
			Status:        scripts.TargetStopped,
			NextRestartAt: &nilTime,
		})
		r.emitChange(sc.ID)
	}
}

func (r *serviceReconciler) handleEndedServiceJob(now time.Time, sc scripts.Script, target scripts.Target, job *jobs.Job) {
	uptime := job.FinishedAt.Sub(job.StartedAt)
	if job.StartedAt.IsZero() || job.FinishedAt.IsZero() {
		uptime = 0
	}

	cleanExit := job.Status == jobs.JobFinished && job.ExitCode == 0
	shouldRestart := sc.RestartPolicy == scripts.RestartAlways ||
		(sc.RestartPolicy == scripts.RestartOnFailure && !cleanExit)

	if !shouldRestart {
		_ = r.scripts.SetTargetDesiredState(sc.ID, target.DeviceID, scripts.DesiredStopped, false)
		lastStatus := job.Status
		lastErr := job.Error
		var nilTime *time.Time
		_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
			Status:        scripts.TargetStopped,
			NextRestartAt: &nilTime,
			LastStatus:    &lastStatus,
			LastError:     &lastErr,
		})
		r.emitChange(sc.ID)
		return
	}

	failures := 0
	if uptime < serviceHealthyUptime {
		failures = target.ConsecutiveFailures + 1
	}
	lastStatus := job.Status
	lastErr := job.Error
	if failures >= serviceCrashLoopLimit {
		_ = r.scripts.SetTargetDesiredState(sc.ID, target.DeviceID, scripts.DesiredStopped, false)
		crashMsg := "crash loop: stopped after consecutive rapid failures"
		if job.Error != "" {
			crashMsg += " (" + job.Error + ")"
		}
		var nilTime *time.Time
		_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
			Status:              scripts.TargetCrashLoop,
			ConsecutiveFailures: &failures,
			NextRestartAt:       &nilTime,
			LastStatus:          &lastStatus,
			LastError:           &crashMsg,
		})
		r.emitChange(sc.ID)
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
	nextPtr := &next
	_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
		Status:              scripts.TargetBackoff,
		ConsecutiveFailures: &failures,
		NextRestartAt:       &nextPtr,
		LastStatus:          &lastStatus,
		LastError:           &lastErr,
	})
	r.emitChange(sc.ID)
}

func (r *serviceReconciler) launchService(now time.Time, sc scripts.Script, target scripts.Target) {
	// Only bake a non-zero grace override when the script explicitly sets
	// stop_after_grace; "inherit" leaves grace 0 so live device policy updates
	// apply immediately without restarting the service.
	grace := 0
	if sc.OnDisconnect == scripts.DisconnectStopAfterGrace {
		grace = fleet.DefaultDisconnectGrace
		if dev, err := r.fleetSvc.Get(target.DeviceID); err == nil && dev.DisconnectGraceSec > 0 {
			grace = dev.DisconnectGraceSec
		}
	}

	cmd, cwd := scripts.EffectiveCommand(sc, &target)
	job, err := r.agentService.RunJobWithOptions(context.Background(), target.DeviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:           sc.ID,
		RunKind:            "service",
		Detach:             !sc.KillOnAgentExit,
		StopCommand:        sc.StopCommand,
		OnDisconnect:       sc.OnDisconnect,
		DisconnectGraceSec: grace,
	})
	if err != nil {
		failures := target.ConsecutiveFailures + 1
		next := now.Add(5 * time.Second)
		nextPtr := &next
		errMsg := err.Error()
		_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
			Status:              scripts.TargetBackoff,
			ConsecutiveFailures: &failures,
			NextRestartAt:       &nextPtr,
			LastError:           &errMsg,
		})
		r.emitChange(sc.ID)
		return
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	empty := ""
	var nilTime *time.Time
	_ = r.scripts.UpdateTargetRuntime(sc.ID, target.DeviceID, scripts.TargetPatch{
		Status:        scripts.TargetRunning,
		CurrentJobID:  &jobID,
		NextRestartAt: &nilTime,
		LastRunAt:     &now,
		LastStatus:    &lastStatus,
		LastError:     &empty,
	})
	r.emitChange(sc.ID)
}
