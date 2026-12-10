package master

import (
	"context"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/scripts"
)

// schedulerInterval must be at most scripts.minInterval (10s) so that an
// "@every 10s" task can fire on every slot. Cron schedules are evaluated in UTC.
const schedulerInterval = 10 * time.Second

// taskScheduler evaluates enabled scheduled task scripts and dispatches runs
// to online targets while recording offline targets as skipped.
type taskScheduler struct {
	scripts       *scripts.Store
	registry      *fleet.Registry
	agentService  *agentstream.Service
	dispatchLocks *deviceDispatchLocker
	stop          <-chan struct{}
	onChange      func(scriptID string)
}

func (s *taskScheduler) emitChange(scriptID string) {
	if s.onChange != nil {
		s.onChange(scriptID)
	}
}

func newTaskScheduler(scriptStore *scripts.Store, registry *fleet.Registry, agentService *agentstream.Service, stop <-chan struct{}) *taskScheduler {
	return &taskScheduler{
		scripts:      scriptStore,
		registry:     registry,
		agentService: agentService,
		stop:         stop,
	}
}

func (s *taskScheduler) loop() {
	ticker := time.NewTicker(schedulerInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.tick(time.Now().UTC())
		}
	}
}

func (s *taskScheduler) tick(now time.Time) {
	due, err := s.scripts.ListDueScheduled(now)
	if err != nil {
		logger.Warn("scheduler: failed to list due scripts: %v", err)
		return
	}
	for _, script := range due {
		markAt := scripts.ScheduledAt(script.Schedule, script.LastScheduledAt, now)
		if err := s.scripts.MarkScheduled(script.ID, markAt); err != nil {
			logger.Warn("scheduler: failed to mark script %s scheduled: %v", script.ID, err)
			continue
		}
		for _, target := range script.Targets {
			s.dispatchTarget(now, script, target)
		}
	}
}

// markSkipped records a scheduled run that did not launch, with the reason
// shown on the target, and announces the change.
func (s *taskScheduler) markSkipped(scriptID, deviceID string, now time.Time, reason string) {
	lastStatus := scripts.TargetSkipped
	_ = s.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
		Status:     scripts.TargetSkipped,
		LastRunAt:  &now,
		LastStatus: &lastStatus,
		LastError:  &reason,
	})
	s.emitChange(scriptID)
}

func (s *taskScheduler) dispatchTarget(now time.Time, script scripts.Script, target scripts.Target) {
	deviceID := target.DeviceID
	if s.dispatchLocks != nil {
		unlock := s.dispatchLocks.lock(deviceID)
		defer unlock()
		if fresh, err := s.scripts.GetTarget(script.ID, deviceID); err == nil {
			target = *fresh
		}
	}
	// Overlap guard: never start a second scheduled run on a device while its
	// previous run is still pending or running.
	if target.CurrentJobID != "" {
		if job, err := s.agentService.GetJob(target.CurrentJobID); err == nil &&
			(job.Status == jobs.JobPending || job.Status == jobs.JobRunning) {
			return
		}
	}

	if !s.agentService.Connected(deviceID) {
		reason := "device offline"
		if dev, err := s.registry.Get(deviceID); err == nil {
			reason = offlineErrorMessage(dev)
		}
		s.markSkipped(script.ID, deviceID, now, reason)
		return
	}

	if reason := checkTaskConflict(s.scripts, s.agentService, script, deviceID); reason != "" {
		s.markSkipped(script.ID, deviceID, now, reason)
		return
	}

	env, err := scripts.ResolveParamEnv(script.Params, nil)
	if err != nil {
		s.markSkipped(script.ID, deviceID, now, err.Error())
		return
	}

	cmd, cwd := scripts.EffectiveCommand(script, &target)
	job, err := s.agentService.RunJobWithOptions(context.Background(), deviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:    script.ID,
		RunKind:     "schedule",
		StopCommand: script.StopCommand,
		TimeoutSec:  script.TimeoutSec,
		Env:         env,
	})
	if err != nil {
		errMsg := err.Error()
		lastStatus := jobs.JobFailed
		_ = s.scripts.UpdateTargetRuntime(script.ID, deviceID, scripts.TargetPatch{
			Status:     scripts.TargetIdle,
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &errMsg,
		})
		s.emitChange(script.ID)
		return
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	_ = s.scripts.UpdateTargetRuntime(script.ID, deviceID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &jobID,
		LastRunAt:    &now,
		LastStatus:   &lastStatus,
		LastError:    scripts.StrPtr(""),
	})
	s.emitChange(script.ID)
}
