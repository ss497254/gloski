package master

import (
	"net/http"

	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/scripts"
)

// Per-target actions on a script: overrides, and start/stop/restart for
// service targets. Script CRUD and manual runs live in script_handlers.go.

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

// loadServiceTarget resolves the path ids for a service-target action,
// writing the error response itself on failure. started/starting phrase the
// kind and disabled messages ("only service scripts can be started").
func (h *scriptHandlers) loadServiceTarget(w http.ResponseWriter, r *http.Request, started, starting string) (scriptID, deviceID string, ok bool) {
	scriptID, deviceID = r.PathValue("id"), r.PathValue("deviceId")
	script, err := h.scripts.Get(scriptID)
	if err != nil {
		writeScriptError(w, err)
		return "", "", false
	}
	if script.Kind != scripts.KindService {
		httpapi.BadRequest(w, "only service scripts can be "+started)
		return "", "", false
	}
	if !script.Enabled {
		httpapi.BadRequest(w, "script is disabled; enable it before "+starting)
		return "", "", false
	}
	if _, err := h.scripts.GetTarget(scriptID, deviceID); err != nil {
		writeScriptError(w, err)
		return "", "", false
	}
	return scriptID, deviceID, true
}

// finishTargetAction closes out a start/stop/restart: wake the reconciler so
// the new desired state applies promptly, announce the change, and answer
// with the fresh target.
func (h *scriptHandlers) finishTargetAction(w http.ResponseWriter, scriptID, deviceID string) {
	if h.reconciler != nil {
		h.reconciler.Wake()
	}
	h.emitChange(scriptID, false)
	updated, _ := h.scripts.GetTarget(scriptID, deviceID)
	httpapi.SuccessWithMessage(w, updated)
}

func (h *scriptHandlers) handleStartTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID, ok := h.loadServiceTarget(w, r, "started", "starting")
	if !ok {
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
	h.finishTargetAction(w, scriptID, deviceID)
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
		h.cancelScriptJob(r.Context(), deviceID, target.CurrentJobID, "service stopped")
	}
	_ = h.scripts.UpdateTargetRuntime(scriptID, deviceID, scripts.TargetPatch{
		Status:        scripts.TargetStopped,
		NextRestartAt: scripts.ClearTime(),
	})
	h.finishTargetAction(w, scriptID, deviceID)
}

func (h *scriptHandlers) handleRestartTarget(w http.ResponseWriter, r *http.Request) {
	scriptID, deviceID, ok := h.loadServiceTarget(w, r, "restarted", "restarting")
	if !ok {
		return
	}
	rec := h.reconciler
	if rec == nil {
		rec = &serviceReconciler{scripts: h.scripts, agentService: h.agentService}
	}
	if err := rec.restartTarget(r.Context(), scriptID, deviceID, "service restarted"); err != nil {
		writeScriptError(w, err)
		return
	}
	h.finishTargetAction(w, scriptID, deviceID)
}
