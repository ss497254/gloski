package master

import (
	"context"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ss497254/gloski/internal/actions"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/metrics"
)

// deviceHandlers owns the dependencies shared by browser requests that operate
// on a device. The master wires one instance into the HTTP and transfer routes.
type deviceHandlers struct {
	agentService *agentstream.Service
	registry     *fleet.Registry
	metricStore  *metrics.Store
	touchStats   func()

	transfersMu sync.Mutex
	transfers   map[string]*transfer

	// Copies between devices: the operations, the master's lifetime (an
	// operation outlives the request that started it) and whether direct
	// device-to-device transfers are allowed.
	fileOps         *fileOpManager
	lifetime        context.Context
	directTransfers func() bool
}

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
	device, err := d.registry.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	httpapi.Success(w, device.Stats)
}

func (d *deviceHandlers) handleDeviceStatsWS(w http.ResponseWriter, r *http.Request) {
	d.touchStats()
	deviceID := r.PathValue("id")
	if _, err := d.registry.Get(deviceID); err != nil {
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
		device, err := d.registry.Get(deviceID)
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

func (d *deviceHandlers) writeDeviceError(w http.ResponseWriter, deviceID string, err error) {
	if errors.Is(err, agentstream.ErrNoAgent) && d.registry != nil && deviceID != "" {
		if device, getErr := d.registry.Get(deviceID); getErr == nil {
			httpapi.ErrorWithCode(w, http.StatusBadGateway, errcode.AgentOffline, offlineErrorMessage(device))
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

// agentErrorCode names the failure of an agent-facing operation with a code
// from internal/errcode: one carried by the error itself, else one derived
// from the agentstream sentinels or the agent's message.
func agentErrorCode(err error) string {
	if code := errcode.Of(err); code != "" {
		return code
	}
	var remote *agentstream.RemoteError
	switch {
	case errors.Is(err, agentstream.ErrNoAgent):
		return errcode.AgentOffline
	case errors.Is(err, agentstream.ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded):
		return errcode.AgentTimeout
	case errors.As(err, &remote):
		if code := errcode.FromMessage(remote.Message); code != "" {
			return code
		}
		return errcode.AgentError
	}
	return ""
}

func writeAgentError(w http.ResponseWriter, err error) {
	var remote *agentstream.RemoteError
	code := agentErrorCode(err)
	switch {
	case errors.Is(err, agentstream.ErrNoAgent):
		httpapi.ErrorWithCode(w, http.StatusBadGateway, code, err.Error())
	case errors.As(err, &remote):
		httpapi.ErrorWithCode(w, http.StatusBadGateway, code, err.Error())
	case errors.Is(err, agentstream.ErrRequestTimeout), errors.Is(err, context.DeadlineExceeded):
		httpapi.ErrorWithCode(w, http.StatusGatewayTimeout, code, err.Error())
	case errors.Is(err, fleet.ErrDeviceNotFound),
		errors.Is(err, fleet.ErrDeploymentNotFound),
		errors.Is(err, jobs.ErrJobNotFound),
		errors.Is(err, actions.ErrActionNotFound):
		httpapi.NotFound(w, err.Error())
	case errors.Is(err, errStopUnreachable), errors.Is(err, errNotDeployed):
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.NotDeployed, err.Error())
	case code != "":
		httpapi.ErrorWithCode(w, http.StatusInternalServerError, code, "agent request failed: "+err.Error())
	default:
		httpapi.InternalError(w, "agent request failed", err.Error())
	}
}
