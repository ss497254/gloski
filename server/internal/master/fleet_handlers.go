package master

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/tailnet"
)

// fleetHandlers owns device queries, device deletion, live fleet event streams,
// and master node info.
type fleetHandlers struct {
	name          string
	version       string
	startedAt     time.Time
	port          int
	registry      *fleet.Registry
	fleetEvents   *fleet.EventHub
	agentService  *agentstream.Service
	installer     *provisioning.Installer
	dist          *agentdist.Dist
	tailnetClient *tailnet.Client
	hasLocalAgent func() bool
	deviceTarget  func(deviceID string) (provisioning.Target, error)
	towerInfo     func() map[string]interface{}
	updateConfig  func(towerSettingsPatch) error
	runMaint      func() (time.Time, error)
	// forgetDevice drops what the master holds in memory for a removed device.
	forgetDevice func(deviceID string)
	ctx          context.Context
}

func (f *fleetHandlers) handleListDevices(w http.ResponseWriter, r *http.Request) {
	list, err := f.registry.List()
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
	dev, err := f.registry.Get(r.PathValue("id"))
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
	if device, err := f.registry.Get(deviceID); err == nil {
		if device.Master && f.hasLocalAgent != nil && f.hasLocalAgent() {
			httpapi.BadRequest(w, "the master device cannot be removed while its local agent is enabled")
			return
		}
		// Remember every deployment for this device before deleting them, so
		// no orphan row can reinstall the agent later and each SSH host key
		// can be cleaned up once nothing uses it.
		linked := []fleet.Deployment{}
		if all, listErr := f.registry.ListDeployments(); listErr == nil {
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
		if err := f.registry.DeleteDeploymentsForDevice(deviceID); err != nil {
			logger.Warn("Failed to delete deployments for device %s: %v", deviceID, err)
		}
		if err := f.agentService.ForgetDevice(deviceID); err != nil {
			logger.Warn("Failed to delete jobs for device %s: %v", deviceID, err)
		}
		if f.forgetDevice != nil {
			f.forgetDevice(deviceID)
		}
	}
	if err := f.registry.Delete(deviceID); err != nil {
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
	deployments, err := f.registry.ListDeployments()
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
	f.fleetEvents.ServeWS(w, r, f.registry.List)
}
