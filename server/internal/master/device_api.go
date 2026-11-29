package master

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ss497254/gloski/internal/actions"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/master/agentstream"
)

var deviceWSUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true // origin is enforced for every route by httpapi.SameOrigin
	},
}

// decodeJSON reads a JSON request body. It insists on a JSON content type so a
// plain HTML form on another site cannot be used to submit commands.
func decodeJSON[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, bool) {
	var value T
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		httpapi.Error(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return value, false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	if err := decoder.Decode(&value); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpapi.Error(w, http.StatusRequestEntityTooLarge, "request body is too large")
		} else {
			httpapi.BadRequest(w, "invalid request body: "+err.Error())
		}
		return value, false
	}
	return value, true
}

func (d *deviceHandlers) handleDeviceStats(w http.ResponseWriter, r *http.Request) {
	d.touchStats()
	device, err := d.fleetSvc.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	httpapi.Success(w, device.Stats)
}

func (d *deviceHandlers) handleDeviceStatsWS(w http.ResponseWriter, r *http.Request) {
	d.touchStats()
	deviceID := r.PathValue("id")
	if _, err := d.fleetSvc.Get(deviceID); err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	connection, err := deviceWSUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer connection.Close()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		d.touchStats()
		device, err := d.fleetSvc.Get(deviceID)
		if err != nil {
			return
		}
		if device.Stats != nil {
			raw, err := json.Marshal(device.Stats)
			if err != nil {
				return
			}
			if err := connection.WriteMessage(websocket.TextMessage, raw); err != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func (d *deviceHandlers) handleDeviceProcesses(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 20
	}
	deviceID := r.PathValue("id")
	raw, err := d.agentService.Processes(r.Context(), deviceID, limit, r.URL.Query().Get("sort"))
	if err != nil {
		d.writeDeviceError(w, deviceID, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}

type devicePolicyRequest struct {
	OnDisconnect       string `json:"on_disconnect"`
	DisconnectGraceSec int    `json:"disconnect_grace_sec"`
}

func (d *deviceHandlers) handleSetDevicePolicy(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeJSON[devicePolicyRequest](w, r, 64<<10)
	if !ok {
		return
	}
	deviceID := r.PathValue("id")
	if err := d.fleetSvc.SetDisconnectPolicy(deviceID, request.OnDisconnect, request.DisconnectGraceSec); err != nil {
		if errors.Is(err, fleet.ErrInvalidPolicy) {
			httpapi.BadRequest(w, err.Error())
			return
		}
		writeAgentError(w, err)
		return
	}
	device, err := d.fleetSvc.Get(deviceID)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	if d.agentService.Connected(deviceID) {
		_ = d.agentService.PushDisconnectPolicy(r.Context(), deviceID, device.OnDisconnect, device.DisconnectGraceSec)
	}
	httpapi.SuccessWithMessage(w, device)
}

func (d *deviceHandlers) writeDeviceError(w http.ResponseWriter, deviceID string, err error) {
	if errors.Is(err, agentstream.ErrNoAgent) && d.fleetSvc != nil && deviceID != "" {
		if device, getErr := d.fleetSvc.Get(deviceID); getErr == nil {
			httpapi.Error(w, http.StatusBadGateway, offlineErrorMessage(device))
			return
		}
	}
	writeAgentError(w, err)
}

func offlineErrorMessage(device *fleet.Device) string {
	if device == nil {
		return agentstream.ErrNoAgent.Error()
	}
	reason := device.OfflineReason
	if reason == "" && device.Deploy != nil && device.Deploy.Status == fleet.DeployFailed && device.Deploy.Error != "" {
		reason = device.Deploy.Error
	}
	if reason == "" && device.Deploy != nil && device.Deploy.Status == fleet.DeployStopped {
		reason = "stopped by owner"
	}
	if reason == "" {
		reason = "agent stream is not connected"
	}
	if device.OfflineSince != nil && !device.OfflineSince.IsZero() {
		return "agent is offline (since " + device.OfflineSince.UTC().Format(time.RFC3339) + "): " + reason
	}
	return "agent is offline: " + reason
}

func writeAgentError(w http.ResponseWriter, err error) {
	var remote *agentstream.RemoteError
	switch {
	case errors.Is(err, agentstream.ErrNoAgent):
		httpapi.Error(w, http.StatusBadGateway, err.Error())
	case errors.As(err, &remote):
		httpapi.Error(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, agentstream.ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded):
		httpapi.Error(w, http.StatusGatewayTimeout, err.Error())
	case errors.Is(err, fleet.ErrDeviceNotFound),
		errors.Is(err, fleet.ErrDeploymentNotFound),
		errors.Is(err, jobs.ErrJobNotFound),
		errors.Is(err, actions.ErrActionNotFound):
		httpapi.NotFound(w, err.Error())
	case errors.Is(err, errStopUnreachable), errors.Is(err, errNotDeployed):
		httpapi.BadRequest(w, err.Error())
	default:
		httpapi.InternalError(w, "agent request failed", err.Error())
	}
}
