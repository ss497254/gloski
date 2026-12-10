package agentstream

import (
	"context"
	"time"

	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
	slogctx "github.com/veqryn/slog-context"
)

// JobRunOptions configures script linkage, the graceful stop command,
// execution timeout, and environment parameters when launching a job.
type JobRunOptions struct {
	ScriptID    string
	RunKind     string
	StopCommand string
	TimeoutSec  int
	Env         map[string]string
}

// RunJob stores a pending job, marks it running and sends it to the device. A
// send failure is recorded as a failed job.
func (svc *Service) RunJob(ctx context.Context, deviceID, command, cwd string) (*jobs.Job, error) {
	return svc.RunJobWithOptions(ctx, deviceID, command, cwd, JobRunOptions{})
}

// RunJobWithOptions launches a job or service on a device. It is a child of
// the agent and ends with it.
func (svc *Service) RunJobWithOptions(ctx context.Context, deviceID, command, cwd string, opts JobRunOptions) (*jobs.Job, error) {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return nil, err
	}
	job, err := svc.jobs.CreateRun(deviceID, command, cwd, opts.ScriptID, opts.RunKind)
	if err != nil {
		return nil, err
	}
	if err := svc.jobs.MarkRunning(job.ID); err != nil {
		return nil, err
	}
	message := &agentv1.MasterMessage{
		RequestId: job.ID,
		Payload: &agentv1.MasterMessage_RunJob{
			RunJob: &agentv1.RunJob{
				Command:     command,
				Cwd:         cwd,
				StopCommand: opts.StopCommand,
				TimeoutSec:  int32(opts.TimeoutSec),
				Env:         opts.Env,
			},
		},
	}
	ctx = slogctx.Prepend(ctx, logger.KeyJob, job.ID)
	if err := conn.command(ctx, message); err != nil {
		_ = svc.jobs.Finish(job.ID, -1, err.Error(), false)
		svc.emitJobChange(deviceID, job.ID)
		return nil, err
	}
	svc.emitJobChange(deviceID, job.ID)
	return job, nil
}

// ActiveBlockingJobs counts unfinished jobs that replacing the agent would
// lose (everything but services, which the reconciler restarts). A
// failed count is an error, not an idle device: the caller must not reinstall
// an agent over jobs it cannot see.
func (svc *Service) ActiveBlockingJobs(deviceID string) (int, error) {
	return svc.jobs.ActiveBlockingCount(deviceID)
}

// ActiveTaskStatus returns the count of active non-service jobs on a device
// and their distinct script IDs.
func (svc *Service) ActiveTaskStatus(deviceID string) (int, []string, error) {
	return svc.jobs.ActiveTaskStatus(deviceID)
}

// CancelJob asks the agent to stop a running job. If the device is offline
// the job is recorded as stopped straight away, and the agent is told to
// stop it when it reconnects.
func (svc *Service) CancelJob(ctx context.Context, deviceID, jobID, reason string) error {
	conn, err := svc.connection(deviceID)
	if err != nil {
		if finishErr := svc.jobs.Finish(jobID, -1, "", true); finishErr != nil {
			return finishErr
		}
		svc.emitJobChange(deviceID, jobID)
		return nil
	}
	svc.stopMu.Lock()
	svc.stopping[jobID] = struct{}{}
	svc.stopMu.Unlock()
	err = conn.command(slogctx.Prepend(ctx, logger.KeyJob, jobID), &agentv1.MasterMessage{
		RequestId: jobID,
		Payload: &agentv1.MasterMessage_Cancel{
			Cancel: &agentv1.CancelRequest{Reason: reason},
		},
	})
	if err != nil {
		svc.stopMu.Lock()
		delete(svc.stopping, jobID)
		svc.stopMu.Unlock()
	}
	return err
}

// Jobs returns the underlying job store.
func (svc *Service) Jobs() *jobs.Store { return svc.jobs }

// ListJobs returns a device's jobs from the master database.
func (svc *Service) ListJobs(deviceID string) ([]jobs.Job, error) { return svc.jobs.List(deviceID) }

// GetJob returns one job.
func (svc *Service) GetJob(id string) (*jobs.Job, error) { return svc.jobs.Get(id) }

// GetJobs loads many jobs by ID in one query; absent IDs are missing from the map.
func (svc *Service) GetJobs(ids []string) (map[string]jobs.Job, error) { return svc.jobs.GetJobs(ids) }

// JobLogPage returns one byte-addressed slice of a job's log.
func (svc *Service) JobLogPage(id, mode string, offset int64, limit int) (*jobs.LogPage, error) {
	return svc.jobs.LogPage(id, mode, offset, limit)
}

// RecentJobs returns the latest jobs across all fleet.
func (svc *Service) RecentJobs(limit int) ([]jobs.Job, error) { return svc.jobs.Recent(limit) }

// ProblemJobs returns failed or abandoned jobs across all fleet.
func (svc *Service) ProblemJobs(limit int) ([]jobs.Job, error) { return svc.jobs.ProblemJobs(limit) }

// ProblemJobsForDevice returns failed or abandoned jobs for one device.
func (svc *Service) ProblemJobsForDevice(deviceID string, limit int) ([]jobs.Job, error) {
	return svc.jobs.ProblemJobsForDevice(deviceID, limit)
}

// ProblemCountsByDevice counts unfinished jobs for every device.
func (svc *Service) ProblemCountsByDevice(ctx context.Context) (map[string]int, error) {
	return svc.jobs.ProblemCountsByDevice(ctx)
}

// DeleteJob removes a job and its logs.
func (svc *Service) DeleteJob(id string) error {
	job, _ := svc.jobs.Get(id)
	if err := svc.jobs.Delete(id); err != nil {
		return err
	}
	if job != nil && svc.onJobChange != nil {
		svc.onJobChange(job.DeviceID, nil, id)
	}
	return nil
}

// PruneJobs deletes terminal jobs finished longer ago than olderThan.
func (svc *Service) PruneJobs(olderThan time.Duration) (int64, error) {
	return svc.jobs.PruneFinished(time.Now().UTC().Add(-olderThan))
}

// ForgetDevice removes a device's jobs and logs.
func (svc *Service) ForgetDevice(deviceID string) error { return svc.jobs.DeleteDevice(deviceID) }
