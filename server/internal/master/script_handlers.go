package master

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/scripts"
)

// deviceDispatchLocker serializes per-device task conflict checks with job
// creation so concurrent /run requests and scheduled ticks cannot race past an
// exclusive script guard.
type deviceDispatchLocker struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (l *deviceDispatchLocker) lock(deviceID string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*sync.Mutex)
	}
	m := l.locks[deviceID]
	if m == nil {
		m = &sync.Mutex{}
		l.locks[deviceID] = m
	}
	l.mu.Unlock()
	m.Lock()
	return m.Unlock
}

type scriptHandlers struct {
	scripts       *scripts.Store
	fleetSvc      *fleet.Registry
	agentService  *agentstream.Service
	reconciler    *serviceReconciler
	dispatchLocks *deviceDispatchLocker
	onChange      func(scriptID string, deleted bool)
}

func (h *scriptHandlers) emitChange(scriptID string, deleted bool) {
	if h.onChange != nil {
		h.onChange(scriptID, deleted)
	}
}

type saveScriptRequest struct {
	Name             string                `json:"name"`
	Kind             string                `json:"kind"`
	Command          string                `json:"command"`
	CWD              string                `json:"cwd"`
	StopCommand      string                `json:"stop_command"`
	Schedule         string                `json:"schedule"`
	Enabled          *bool                 `json:"enabled"`
	RestartPolicy    string                `json:"restart_policy"`
	TimeoutSec       int                   `json:"timeout_sec"`
	ConfirmBeforeRun bool                  `json:"confirm_before_run"`
	Exclusive        bool                  `json:"exclusive"`
	Params           []scripts.ScriptParam `json:"params"`
	DeviceIDs        []string              `json:"device_ids"`
}

type runScriptRequest struct {
	DeviceIDs []string          `json:"device_ids"`
	Command   string            `json:"command"`
	CWD       string            `json:"cwd"`
	Params    map[string]string `json:"params"`
}

type updateTargetRequest struct {
	CommandOverride string `json:"command_override"`
	CWDOverride     string `json:"cwd_override"`
}

func (h *scriptHandlers) handleListScripts(w http.ResponseWriter, r *http.Request) {
	deviceID := r.URL.Query().Get("device_id")
	var (
		list []scripts.Script
		err  error
	)
	if deviceID != "" {
		list, err = h.scripts.ListForDevice(deviceID)
	} else {
		list, err = h.scripts.List()
	}
	if err != nil {
		httpapi.InternalError(w, "failed to list scripts", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"scripts": list})
}

func (h *scriptHandlers) handleGetScript(w http.ResponseWriter, r *http.Request) {
	sc, err := h.scripts.Get(r.PathValue("id"))
	if err != nil {
		writeScriptError(w, err)
		return
	}
	httpapi.SuccessWithMessage(w, sc)
}

func (h *scriptHandlers) handleCreateScript(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[saveScriptRequest](w, r, 1<<20)
	if !ok {
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sc, err := h.scripts.Create(scripts.SaveInput{
		Name:             req.Name,
		Kind:             req.Kind,
		Command:          req.Command,
		CWD:              req.CWD,
		StopCommand:      req.StopCommand,
		Schedule:         req.Schedule,
		Enabled:          enabled,
		RestartPolicy:    req.RestartPolicy,
		TimeoutSec:       req.TimeoutSec,
		ConfirmBeforeRun: req.ConfirmBeforeRun,
		Exclusive:        req.Exclusive,
		Params:           req.Params,
		DeviceIDs:        req.DeviceIDs,
	})
	if err != nil {
		writeScriptError(w, err)
		return
	}
	h.emitChange(sc.ID, false)
	httpapi.SuccessWithMessage(w, sc)
}

func (h *scriptHandlers) handleUpdateScript(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[saveScriptRequest](w, r, 1<<20)
	if !ok {
		return
	}
	id := r.PathValue("id")
	existing, err := h.scripts.Get(id)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	sc, err := h.scripts.Update(id, scripts.SaveInput{
		Name:             req.Name,
		Kind:             req.Kind,
		Command:          req.Command,
		CWD:              req.CWD,
		StopCommand:      req.StopCommand,
		Schedule:         req.Schedule,
		Enabled:          enabled,
		RestartPolicy:    req.RestartPolicy,
		TimeoutSec:       req.TimeoutSec,
		ConfirmBeforeRun: req.ConfirmBeforeRun,
		Exclusive:        req.Exclusive,
		Params:           req.Params,
		DeviceIDs:        req.DeviceIDs,
	})
	if err != nil {
		writeScriptError(w, err)
		return
	}

	// If a service was disabled, switched to a task, or had targets removed,
	// cancel active service runs unconditionally.
	if existing.Kind == scripts.KindService {
		kept := make(map[string]bool, len(sc.Targets))
		for _, t := range sc.Targets {
			kept[t.DeviceID] = true
		}
		stopAll := sc.Kind != scripts.KindService || !sc.Enabled
		toStop := []scripts.Target{}
		for _, target := range existing.Targets {
			if (!stopAll && kept[target.DeviceID]) || target.CurrentJobID == "" {
				continue
			}
			toStop = append(toStop, target)
		}
		h.cancelTargetJobs(r.Context(), toStop, "service disabled, converted, or target removed")
	}
	if h.reconciler != nil {
		h.reconciler.Wake()
	}
	h.emitChange(sc.ID, false)
	httpapi.SuccessWithMessage(w, sc)
}

func (h *scriptHandlers) handleDeleteScript(w http.ResponseWriter, r *http.Request) {
	sc, err := h.scripts.Get(r.PathValue("id"))
	if err != nil {
		writeScriptError(w, err)
		return
	}
	h.cancelTargetJobs(r.Context(), sc.Targets, "script deleted")
	if err := h.scripts.Delete(sc.ID); err != nil {
		writeScriptError(w, err)
		return
	}
	h.emitChange(sc.ID, true)
	httpapi.SuccessWithMessage(w, nil)
}

// cancelTargetJobs stops the active runs of the given targets. It deliberately
// does not check whether a device is connected: CancelJob marks an offline job
// stopped, so the reconciler stops it when the agent comes back. Gating on
// Connected here is what left deleted scripts running on offline devices.
func (h *scriptHandlers) cancelTargetJobs(ctx context.Context, targets []scripts.Target, reason string) {
	for _, target := range targets {
		if target.CurrentJobID == "" {
			continue
		}
		job, err := h.agentService.GetJob(target.CurrentJobID)
		if err != nil || (job.Status != jobs.JobPending && job.Status != jobs.JobRunning) {
			continue
		}
		if h.reconciler != nil {
			h.reconciler.cancelJobOnce(ctx, target.DeviceID, job.ID, reason)
		} else {
			_ = h.agentService.CancelJob(ctx, target.DeviceID, job.ID, reason)
		}
	}
}

func checkTaskConflict(scriptStore *scripts.Store, agentSvc *agentstream.Service, sc scripts.Script, deviceID string) string {
	total, activeScriptIDs, err := agentSvc.ActiveTaskStatus(deviceID)
	if err != nil || total == 0 {
		return ""
	}
	if sc.Exclusive {
		return "skipped: exclusive script cannot run while another task is active on this device"
	}
	if exclusiveRunning, err := scriptStore.AnyExclusive(activeScriptIDs); err == nil && exclusiveRunning {
		return "skipped: an exclusive script is currently running on this device"
	}
	return ""
}

func (h *scriptHandlers) handleRunScript(w http.ResponseWriter, r *http.Request) {
	sc, err := h.scripts.Get(r.PathValue("id"))
	if err != nil {
		writeScriptError(w, err)
		return
	}
	var req runScriptRequest
	if r.ContentLength > 0 {
		decoded, ok := decodeJSON[runScriptRequest](w, r, 1<<20)
		if !ok {
			return
		}
		req = decoded
	}

	env, err := scripts.ResolveParamEnv(sc.Params, req.Params)
	if err != nil {
		writeScriptError(w, err)
		return
	}

	deviceIDs := req.DeviceIDs
	if len(deviceIDs) == 0 {
		for _, target := range sc.Targets {
			deviceIDs = append(deviceIDs, target.DeviceID)
		}
	}
	if len(deviceIDs) == 0 {
		httpapi.BadRequest(w, "script has no target devices")
		return
	}

	targetByDevice := make(map[string]*scripts.Target, len(sc.Targets))
	for i := range sc.Targets {
		targetByDevice[sc.Targets[i].DeviceID] = &sc.Targets[i]
	}

	now := time.Now().UTC()
	results := make([]scripts.RunResult, 0, len(deviceIDs))
	for _, deviceID := range deviceIDs {
		results = append(results, h.runTarget(r.Context(), now, *sc, targetByDevice[deviceID], deviceID, req.Command, req.CWD, env))
	}
	h.emitChange(sc.ID, false)
	httpapi.SuccessWithMessage(w, map[string]interface{}{"results": results})
}

func (h *scriptHandlers) runTarget(ctx context.Context, now time.Time, sc scripts.Script, target *scripts.Target, deviceID, cmdOverride, cwdOverride string, env map[string]string) scripts.RunResult {
	if h.dispatchLocks != nil {
		unlock := h.dispatchLocks.lock(deviceID)
		defer unlock()
	}

	if !h.agentService.Connected(deviceID) {
		msg := "agent is offline"
		if dev, err := h.fleetSvc.Get(deviceID); err == nil {
			msg = offlineErrorMessage(dev)
		}
		lastStatus := "failed"
		_ = h.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &msg,
		})
		return scripts.RunResult{DeviceID: deviceID, Status: "offline", Error: msg}
	}

	if reason := checkTaskConflict(h.scripts, h.agentService, sc, deviceID); reason != "" {
		return scripts.RunResult{DeviceID: deviceID, Status: scripts.TargetSkipped, Error: reason}
	}

	cmd, cwd := scripts.EffectiveCommand(sc, target)
	if cmdOverride != "" {
		cmd = cmdOverride
	}
	if cwdOverride != "" {
		cwd = cwdOverride
	}

	job, err := h.agentService.RunJobWithOptions(ctx, deviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:    sc.ID,
		RunKind:     "task",
		StopCommand: sc.StopCommand,
		TimeoutSec:  sc.TimeoutSec,
		Env:         env,
	})
	if err != nil {
		errMsg := err.Error()
		lastStatus := "failed"
		_ = h.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
			LastRunAt:  &now,
			LastStatus: &lastStatus,
			LastError:  &errMsg,
		})
		return scripts.RunResult{DeviceID: deviceID, Status: "failed", Error: errMsg}
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	empty := ""
	_ = h.scripts.UpdateTargetRuntime(sc.ID, deviceID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &jobID,
		LastRunAt:    &now,
		LastStatus:   &lastStatus,
		LastError:    &empty,
	})
	return scripts.RunResult{DeviceID: deviceID, JobID: job.ID, Status: jobs.JobRunning}
}

func (h *scriptHandlers) handleUpdateTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID := r.PathValue("id"), r.PathValue("deviceId")
	req, ok := decodeJSON[updateTargetRequest](w, r, 1<<20)
	if !ok {
		return
	}
	if err := h.scripts.UpdateTargetOverrides(scriptID, deviceID, req.CommandOverride, req.CWDOverride); err != nil {
		writeScriptError(w, err)
		return
	}
	updated, err := h.scripts.GetTarget(scriptID, deviceID)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	h.emitChange(scriptID, false)
	httpapi.SuccessWithMessage(w, updated)
}

func (h *scriptHandlers) handleStartTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID := r.PathValue("id"), r.PathValue("deviceId")
	sc, err := h.scripts.Get(scriptID)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	if sc.Kind != scripts.KindService {
		httpapi.BadRequest(w, "only service scripts can be started")
		return
	}
	if !sc.Enabled {
		httpapi.BadRequest(w, "script is disabled; enable it before starting")
		return
	}
	if _, err := h.scripts.GetTarget(scriptID, deviceID); err != nil {
		writeScriptError(w, err)
		return
	}
	// Desired state is master-owned and persisted: setting it while the
	// device is offline is fine. The reconciler launches the service when
	// the agent reconnects, the same way it revives a service whose agent
	// exited. Stop already worked this way; Start now matches it.
	if err := h.scripts.SetTargetDesiredState(scriptID, deviceID, scripts.DesiredRunning, true); err != nil {
		writeScriptError(w, err)
		return
	}
	if !h.agentService.Connected(deviceID) {
		// Nothing will reconcile until the agent returns, so clear the
		// stale runtime badge now instead of leaving e.g. crash_loop up.
		_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
			Status: scripts.TargetIdle,
		})
	}
	if h.reconciler != nil {
		h.reconciler.Wake()
	}
	h.emitChange(scriptID, false)
	target, _ := h.scripts.GetTarget(scriptID, deviceID)
	httpapi.SuccessWithMessage(w, target)
}

func (h *scriptHandlers) handleStopTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID := r.PathValue("id"), r.PathValue("deviceId")
	target, err := h.scripts.GetTarget(scriptID, deviceID)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	if err := h.scripts.SetTargetDesiredState(scriptID, deviceID, scripts.DesiredStopped, false); err != nil {
		writeScriptError(w, err)
		return
	}
	if target.CurrentJobID != "" {
		if h.reconciler != nil {
			h.reconciler.cancelJobOnce(r.Context(), deviceID, target.CurrentJobID, "service stopped")
		} else {
			_ = h.agentService.CancelJob(r.Context(), deviceID, target.CurrentJobID, "service stopped")
		}
	}
	var nilTime *time.Time
	_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
		Status:        scripts.TargetStopped,
		NextRestartAt: &nilTime,
	})
	if h.reconciler != nil {
		h.reconciler.Wake()
	}
	h.emitChange(scriptID, false)
	updated, _ := h.scripts.GetTarget(scriptID, deviceID)
	httpapi.SuccessWithMessage(w, updated)
}

func (h *scriptHandlers) handleRestartTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID := r.PathValue("id"), r.PathValue("deviceId")
	sc, err := h.scripts.Get(scriptID)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	if sc.Kind != scripts.KindService {
		httpapi.BadRequest(w, "only service scripts can be restarted")
		return
	}
	if !sc.Enabled {
		httpapi.BadRequest(w, "script is disabled; enable it before restarting")
		return
	}
	target, err := h.scripts.GetTarget(scriptID, deviceID)
	if err != nil {
		writeScriptError(w, err)
		return
	}
	// Like Start, Restart only records desired state when the device is
	// offline. With an active job the target waits in TargetRestarting and
	// the reconciler cancels the old job and launches its replacement when
	// the agent reconnects; without one it launches straight away then.
	connected := h.agentService.Connected(deviceID)

	var nilTime *time.Time
	activeJob := false
	if target.CurrentJobID != "" {
		if job, jobErr := h.agentService.GetJob(target.CurrentJobID); jobErr == nil &&
			(job.Status == jobs.JobPending || job.Status == jobs.JobRunning) {
			activeJob = true
			if connected {
				if h.reconciler != nil {
					h.reconciler.cancelJobOnce(r.Context(), deviceID, job.ID, "service restarted")
				} else {
					_ = h.agentService.CancelJob(r.Context(), deviceID, job.ID, "service restarted")
				}
			}
		}
	}

	if err := h.scripts.SetTargetDesiredState(scriptID, deviceID, scripts.DesiredRunning, true); err != nil {
		writeScriptError(w, err)
		return
	}
	if activeJob {
		// Keep CurrentJobID and wait in TargetRestarting until the old job exits.
		_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
			Status:        scripts.TargetRestarting,
			NextRestartAt: &nilTime,
		})
	} else {
		emptyJob := ""
		_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
			Status:        scripts.TargetIdle,
			CurrentJobID:  &emptyJob,
			NextRestartAt: &nilTime,
		})
	}
	if h.reconciler != nil {
		h.reconciler.Wake()
	}
	h.emitChange(scriptID, false)
	updated, _ := h.scripts.GetTarget(scriptID, deviceID)
	httpapi.SuccessWithMessage(w, updated)
}

func writeScriptError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, scripts.ErrScriptNotFound), errors.Is(err, scripts.ErrTargetNotFound):
		httpapi.NotFound(w, err.Error())
	case errors.Is(err, scripts.ErrInvalidScript):
		httpapi.BadRequest(w, err.Error())
	default:
		httpapi.InternalError(w, "script operation failed", err.Error())
	}
}
