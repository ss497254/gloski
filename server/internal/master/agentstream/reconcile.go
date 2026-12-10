package agentstream

import (
	"time"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

// abandonReason explains why an agent came back without jobs it was running.
// Away for longer than the grace period means the agent stopped them and
// exited (it could not reach the master, or the device was off); otherwise it
// was restarted (replaced, killed or crashed). lastSeen is zero for a new
// device. The master cannot tell these apart for sure, so the reason only
// states what it knows.
func (svc *Service) abandonReason(lastSeen time.Time) string {
	grace := time.Duration(svc.masterGraceSec.Load()) * time.Second
	if !lastSeen.IsZero() && grace > 0 && time.Since(lastSeen) >= grace {
		return "agent exited: away from the master for more than " + grace.String()
	}
	return "agent restarted"
}

// reconcileJobs settles job state when an agent (re)connects. For each job
// the agent holds, the master says where to resume or to forget it. Jobs the
// master is waiting on that the agent does not hold are abandoned: the agent
// process that ran them is gone, and reason says why.
func (svc *Service) reconcileJobs(deviceID string, states []*agentv1.JobState, reason string) []*agentv1.JobResume {
	held := make(map[string]bool, len(states))
	resumes := make([]*agentv1.JobResume, 0, len(states))
	for _, state := range states {
		acked, active, err := svc.jobs.Resume(deviceID, state.GetId())
		if err != nil {
			// Not knowing the job's status is not the same as knowing it is
			// gone. Keep the agent holding it and let the next reconnect
			// settle it, rather than telling the agent to drop a live job.
			logger.Warn("Failed to resume job %s on %s: %v", state.GetId(), deviceID, err)
			held[state.GetId()] = true
			resumes = append(resumes, &agentv1.JobResume{Id: state.GetId(), AckedSeq: acked})
			continue
		}
		if active {
			held[state.GetId()] = true
			if state.GetPid() > 0 {
				_ = svc.jobs.SetPID(state.GetId(), int(state.GetPid()))
			}
		}
		resumes = append(resumes, &agentv1.JobResume{Id: state.GetId(), AckedSeq: acked, Forget: !active})
	}
	abandoned, err := svc.jobs.AbandonMissingIDs(deviceID, held, reason)
	if err != nil {
		logger.Warn("Failed to reconcile jobs for %s: %v", deviceID, err)
	}
	for _, id := range abandoned {
		// An abandoned job never sends a result, so its stopping marker
		// would otherwise leak for the life of the master.
		svc.stopMu.Lock()
		delete(svc.stopping, id)
		svc.stopMu.Unlock()
		svc.emitJobChange(deviceID, id)
	}
	return resumes
}
