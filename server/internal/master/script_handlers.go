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
	registry      *fleet.Registry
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

	HealthcheckCommand     string `json:"healthcheck_command"`
	HealthcheckIntervalSec int    `json:"healthcheck_interval_sec"`
	HealthcheckFailures    int    `json:"healthcheck_failures"`
}

// saveInput converts the wire shape to the store shape. Enabled defaults to
// true when the client omits it, so a script saved from a bare form is on.
func (req saveScriptRequest) saveInput() scripts.SaveInput {
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return scripts.SaveInput{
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

		HealthcheckCommand:     req.HealthcheckCommand,
		HealthcheckIntervalSec: req.HealthcheckIntervalSec,
		HealthcheckFailures:    req.HealthcheckFailures,
	}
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
	script, err := h.scripts.Get(r.PathValue("id"))
	if err != nil {
		writeScriptError(w, err)
		return
	}
	httpapi.SuccessWithMessage(w, script)
}

func (h *scriptHandlers) handleCreateScript(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[saveScriptRequest](w, r, 1<<20)
	if !ok {
		return
	}
	script, err := h.scripts.Create(req.saveInput())
	if err != nil {
		writeScriptError(w, err)
		return
	}
	h.emitChange(script.ID, false)
	httpapi.SuccessWithMessage(w, script)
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
	script, err := h.scripts.Update(id, req.saveInput())
	if err != nil {
		writeScriptError(w, err)
		return
	}

	// If a service was disabled, switched to a task, or had targets removed,
	// cancel active service runs unconditionally.
	if existing.Kind == scripts.KindService {
		kept := make(map[string]bool, len(script.Targets))
		for _, t := range script.Targets {
			kept[t.DeviceID] = true
		}
		stopAll := script.Kind != scripts.KindService || !script.Enabled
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
	h.emitChange(script.ID, false)
	httpapi.SuccessWithMessage(w, script)
}

func (h *scriptHandlers) handleDeleteScript(w http.ResponseWriter, r *http.Request) {
	script, err := h.scripts.Get(r.PathValue("id"))
	if err != nil {
		writeScriptError(w, err)
		return
	}
	h.cancelTargetJobs(r.Context(), script.Targets, "script deleted")
	if err := h.scripts.Delete(script.ID); err != nil {
		writeScriptError(w, err)
		return
	}
	h.emitChange(script.ID, true)
	httpapi.SuccessWithMessage(w, nil)
}

// cancelScriptJob asks for one job to stop, through the reconciler when one
// is wired (it owns services and dedupes repeat cancels) and directly
// otherwise.
func (h *scriptHandlers) cancelScriptJob(ctx context.Context, deviceID, jobID, reason string) {
	if h.reconciler != nil {
		h.reconciler.cancelJobOnce(ctx, deviceID, jobID, reason)
	} else {
		_ = h.agentService.CancelJob(ctx, deviceID, jobID, reason)
	}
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
		h.cancelScriptJob(ctx, target.DeviceID, job.ID, reason)
	}
}

func checkTaskConflict(scriptStore *scripts.Store, agentSvc *agentstream.Service, script scripts.Script, deviceID string) string {
	total, activeScriptIDs, err := agentSvc.ActiveTaskStatus(deviceID)
	if err != nil || total == 0 {
		return ""
	}
	if script.Exclusive {
		return "skipped: exclusive script cannot run while another task is active on this device"
	}
	if exclusiveRunning, err := scriptStore.AnyExclusive(activeScriptIDs); err == nil && exclusiveRunning {
		return "skipped: an exclusive script is currently running on this device"
	}
	return ""
}

func (h *scriptHandlers) handleRunScript(w http.ResponseWriter, r *http.Request) {
	script, err := h.scripts.Get(r.PathValue("id"))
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

	env, err := scripts.ResolveParamEnv(script.Params, req.Params)
	if err != nil {
		writeScriptError(w, err)
		return
	}

	deviceIDs := req.DeviceIDs
	if len(deviceIDs) == 0 {
		for _, target := range script.Targets {
			deviceIDs = append(deviceIDs, target.DeviceID)
		}
	}
	if len(deviceIDs) == 0 {
		httpapi.BadRequest(w, "script has no target devices")
		return
	}

	targetByDevice := make(map[string]*scripts.Target, len(script.Targets))
	for i := range script.Targets {
		targetByDevice[script.Targets[i].DeviceID] = &script.Targets[i]
	}

	now := time.Now().UTC()
	results := make([]scripts.RunResult, 0, len(deviceIDs))
	for _, deviceID := range deviceIDs {
		results = append(results, h.runTarget(r.Context(), now, *script, targetByDevice[deviceID], deviceID, req.Command, req.CWD, env))
	}
	h.emitChange(script.ID, false)
	httpapi.SuccessWithMessage(w, map[string]interface{}{"results": results})
}

// recordRunFailure stamps a target's last run as failed with the reason, for
// the offline and launch-error paths of a manual run.
func (h *scriptHandlers) recordRunFailure(scriptID, deviceID string, now time.Time, msg string) {
	lastStatus := "failed"
	_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
		LastRunAt:  &now,
		LastStatus: &lastStatus,
		LastError:  &msg,
	})
}

func (h *scriptHandlers) runTarget(ctx context.Context, now time.Time, script scripts.Script, target *scripts.Target, deviceID, cmdOverride, cwdOverride string, env map[string]string) scripts.RunResult {
	if h.dispatchLocks != nil {
		unlock := h.dispatchLocks.lock(deviceID)
		defer unlock()
	}

	if !h.agentService.Connected(deviceID) {
		msg := "agent is offline"
		if dev, err := h.registry.Get(deviceID); err == nil {
			msg = offlineErrorMessage(dev)
		}
		h.recordRunFailure(script.ID, deviceID, now, msg)
		return scripts.RunResult{DeviceID: deviceID, Status: "offline", Error: msg}
	}

	if reason := checkTaskConflict(h.scripts, h.agentService, script, deviceID); reason != "" {
		return scripts.RunResult{DeviceID: deviceID, Status: scripts.TargetSkipped, Error: reason}
	}

	cmd, cwd := scripts.EffectiveCommand(script, target)
	if cmdOverride != "" {
		cmd = cmdOverride
	}
	if cwdOverride != "" {
		cwd = cwdOverride
	}

	job, err := h.agentService.RunJobWithOptions(ctx, deviceID, cmd, cwd, agentstream.JobRunOptions{
		ScriptID:    script.ID,
		RunKind:     "task",
		StopCommand: script.StopCommand,
		TimeoutSec:  script.TimeoutSec,
		Env:         env,
	})
	if err != nil {
		errMsg := err.Error()
		h.recordRunFailure(script.ID, deviceID, now, errMsg)
		return scripts.RunResult{DeviceID: deviceID, Status: "failed", Error: errMsg}
	}

	jobID := job.ID
	lastStatus := jobs.JobRunning
	_ = h.scripts.UpdateTargetRuntime(script.ID, deviceID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &jobID,
		LastRunAt:    &now,
		LastStatus:   &lastStatus,
		LastError:    scripts.StrPtr(""),
	})
	return scripts.RunResult{DeviceID: deviceID, JobID: job.ID, Status: jobs.JobRunning}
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
