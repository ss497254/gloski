package master

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
)

func (f *fleetHandlers) handleTowerInfo(w http.ResponseWriter, r *http.Request) {
	httpapi.SuccessWithMessage(w, f.towerInfo())
}

func (f *fleetHandlers) handleUpdateTowerSettings(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[towerSettingsPatch](w, r, 64<<10)
	if !ok {
		return
	}
	if err := f.updateConfig(req); err != nil {
		if errors.Is(err, errInvalidSetting) {
			httpapi.BadRequest(w, err.Error())
			return
		}
		httpapi.InternalError(w, "failed to save settings", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, f.towerInfo())
}

func (f *fleetHandlers) handleRunMaintenance(w http.ResponseWriter, r *http.Request) {
	ranAt, err := f.runMaint()
	if err != nil {
		httpapi.InternalError(w, "maintenance failed", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"last_maintenance_at": ranAt,
	})
}

func (f *fleetHandlers) handleListDevices(w http.ResponseWriter, r *http.Request) {
	list, err := f.fleetSvc.List()
	if err != nil {
		httpapi.InternalError(w, "failed to list devices", err.Error())
		return
	}
	if list == nil {
		list = []fleet.Device{}
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"devices": list})
}

func (f *fleetHandlers) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	dev, err := f.fleetSvc.Get(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, fleet.ErrDeviceNotFound) {
			httpapi.NotFound(w, "device not found")
			return
		}
		httpapi.InternalError(w, "failed to get device", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, dev)
}

func (f *fleetHandlers) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	deviceID := r.PathValue("id")
	if device, err := f.fleetSvc.Get(deviceID); err == nil {
		if device.Master && f.hasLocalAgent != nil && f.hasLocalAgent() {
			httpapi.BadRequest(w, "the master device cannot be removed while its local agent is enabled")
			return
		}
		// Stop the agent before forgetting it. A removed device whose agent
		// kept running would simply enrol again on its next reconnect.
		if err := f.agentService.Shutdown(deviceID, agentstream.ShutdownUninstall); err == nil {
			f.agentService.Disconnect(deviceID)
		} else if target, err := f.deviceTarget(deviceID); err == nil {
			// Offline, but installed over SSH: clean it up from this side.
			go func() {
				ctx, cancel := context.WithTimeout(f.ctx, 60*time.Second)
				defer cancel()
				if _, err := f.installer.Remove(ctx, target); err != nil {
					logger.Warn("Could not uninstall the agent on %s over SSH: %v", target.Host, err)
				}
			}()
		}
		if device.DeployID != "" {
			if err := f.fleetSvc.DeleteDeployment(device.DeployID); err != nil {
				logger.Warn("Failed to delete deployment for device %s: %v", deviceID, err)
			}
		}
		if err := f.agentService.ForgetDevice(deviceID); err != nil {
			logger.Warn("Failed to delete jobs for device %s: %v", deviceID, err)
		}
	}
	if err := f.fleetSvc.Delete(deviceID); err != nil {
		if errors.Is(err, fleet.ErrDeviceNotFound) {
			httpapi.NotFound(w, "device not found")
			return
		}
		httpapi.InternalError(w, "failed to remove device", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]bool{"removed": true})
}

func (f *fleetHandlers) handleFleetWS(w http.ResponseWriter, r *http.Request) {
	f.fleetEvents.ServeWS(w, r, f.fleetSvc.List)
}
