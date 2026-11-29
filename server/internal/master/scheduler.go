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
	fleetSvc      *fleet.Registry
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

func newTaskScheduler(scriptStore *scripts.Store, fleetSvc *fleet.Registry, agentService *agentstream.Service, stop <-chan struct{}) *taskScheduler {
	return &taskScheduler{
		scripts:      scriptStore,
		fleetSvc:     fleetSvc,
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
	for _, sc := range due {
		markAt := scripts.ScheduledAt(sc.Schedule, sc.LastScheduledAt, now)
		if err := s.scripts.MarkScheduled(sc.ID, markAt); err != nil {
			logger.Warn("scheduler: failed to mark script %s scheduled: %v", sc.ID, err)
			continue
		}
		for _, target := range sc.Targets {
			s.dispatchTarget(now, sc, target)
		}
	}
}

func (s *taskScheduler) dispatchTarget(now time.Time, sc scripts.Script, target scripts.Target) {
	deviceID := target.DeviceID
	if s.dispatchLocks != nil {
		unlock := s.dispatchLocks.lock(deviceID)
		defer unlock()
		if fresh, err := s.scripts.GetTarget(sc.ID, deviceID); err == nil {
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
		if dev, err := s.fleetSvc.Get(deviceID); err == nil {
			reason = offlineErrorMessage(dev)
		}
		lastStatus := scripts.TargetSkipped
		_ = s.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			Status:     scripts.TargetSkipped,
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &reason,
		})
		s.emitChange(sc.ID)
		return
	}

	if reason := checkTaskConflict(s.scripts, s.agentService, sc, deviceID); reason != "" {
		lastStatus := scripts.TargetSkipped
		_ = s.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			Status:     scripts.TargetSkipped,
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &reason,
		})
		s.emitChange(sc.ID)
		return
	}

	env, err := scripts.ResolveParamEnv(sc.Params, nil)
	if err != nil {
		reason := err.Error()
		lastStatus := scripts.TargetSkipped
		_ = s.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			Status:     scripts.TargetSkipped,
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &reason,
		})
		s.emitChange(sc.ID)
		return
	}

	cmd, cwd := scripts.EffectiveCommand(sc, &target)
	job, err := s.agentService.RunJobWithOptions(context.Background(), deviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:     sc.ID,
		RunKind:      "schedule",
		Detach:       !sc.KillOnAgentExit,
		StopCommand:  sc.StopCommand,
		OnDisconnect: sc.OnDisconnect,
		TimeoutSec:   sc.TimeoutSec,
		Env:          env,
	})
	if err != nil {
		errMsg := err.Error()
		lastStatus := jobs.JobFailed
		_ = s.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			Status:     scripts.TargetIdle,
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &errMsg,
		})
		s.emitChange(sc.ID)
		return
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	empty := ""
	_ = s.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &jobID,
		LastRunAt:    &now,
		LastStatus:   &lastStatus,
		LastError:    &empty,
	})
	s.emitChange(sc.ID)
}
