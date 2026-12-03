package master

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/routine"
)

func (f *fleetHandlers) handleTowerInfo(w http.ResponseWriter, r *http.Request) {
	httpapi.SuccessWithMessage(w, f.towerInfo())
}

func (f *fleetHandlers) handleUpdateTowerSettings(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeJSON[towerSettingsPatch](w, r, 64<<10)
	if !ok {
		return
	}
	// Refuse a list that would lock out the browser making this change: the
	// next write from the same page would be rejected with no way back.
	if req.AllowedOrigins != nil && !httpapi.OriginAllowed(r, cleanOrigins(*req.AllowedOrigins)) {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingInvalid,
			fmt.Sprintf("allowed_origins would block this browser (origin %q); add it to the list", r.Header.Get("Origin")))
		return
	}
	if err := f.updateConfig(req); err != nil {
		if errors.Is(err, errSettingPinned) {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingPinned, err.Error())
			return
		}
		if errors.Is(err, errInvalidSetting) {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.SettingInvalid, err.Error())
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
		// Remember every deployment for this device before deleting them, so
		// no orphan row can reinstall the agent later and each SSH host key
		// can be cleaned up once nothing uses it.
		linked := []fleet.Deployment{}
		if all, listErr := f.fleetSvc.ListDeployments(); listErr == nil {
			for _, dep := range all {
				if dep.DeviceID == deviceID {
					linked = append(linked, dep)
				}
			}
		}
		forgetHosts := func() {
			for _, dep := range linked {
				f.forgetDeviceHostIfUnused(dep.Host, dep.SSHPort, dep.ID)
			}
			if len(linked) == 0 && device.Deploy != nil {
				f.forgetDeviceHostIfUnused(device.Deploy.Host, device.Deploy.SSHPort, device.DeployID)
			}
		}

		// Stop the agent before forgetting it. A removed device whose agent
		// kept running would simply enrol again on its next reconnect.
		uninstalledOnline := false
		if err := f.agentService.Shutdown(r.Context(), deviceID, agentstream.ShutdownUninstall); err == nil {
			uninstalledOnline = f.agentService.WaitDisconnect(deviceID, 2*time.Second)
			f.agentService.Disconnect(deviceID)
		}
		if !uninstalledOnline {
			if target, err := f.deviceTarget(deviceID); err == nil {
				// Offline or did not disconnect in time: clean it up over SSH.
				go routine.SafeWrap(func() {
					if f.installer != nil {
						ctx, cancel := context.WithTimeout(f.ctx, 60*time.Second)
						if _, err := f.installer.Remove(ctx, target); err != nil {
							logger.Warn("Could not uninstall the agent on %s over SSH: %v", target.Host, err)
						}
						cancel()
					}
					forgetHosts()
				})
			}
		} else {
			forgetHosts()
		}
		if err := f.fleetSvc.DeleteDeploymentsForDevice(deviceID); err != nil {
			logger.Warn("Failed to delete deployments for device %s: %v", deviceID, err)
		}
		if err := f.agentService.ForgetDevice(deviceID); err != nil {
			logger.Warn("Failed to delete jobs for device %s: %v", deviceID, err)
		}
		if f.forgetDevice != nil {
			f.forgetDevice(deviceID)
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

func (f *fleetHandlers) forgetDeviceHostIfUnused(host string, sshPort int, removedDeployID string) {
	if f.installer == nil || host == "" {
		return
	}
	deployments, err := f.fleetSvc.ListDeployments()
	if err == nil {
		for i := range deployments {
			if deployments[i].ID == removedDeployID {
				continue
			}
			port := deployments[i].SSHPort
			if port == 0 {
				port = 22
			}
			targetPort := sshPort
			if targetPort == 0 {
				targetPort = 22
			}
			if deployments[i].Host == host && port == targetPort {
				return
			}
		}
	}
	if err := f.installer.ForgetHost(host, sshPort); err != nil {
		logger.Warn("Failed to remove %s from known_hosts: %v", host, err)
	}
}

func (f *fleetHandlers) handleFleetWS(w http.ResponseWriter, r *http.Request) {
	f.fleetEvents.ServeWS(w, r, f.fleetSvc.List)
}
