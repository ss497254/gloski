package master

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
)

// deviceCondition is one named observation about a device, shaped like a
// Kubernetes condition: a status, a machine-readable reason, a human
// message, when it last changed and when it was last probed. Computed
// from cached facts only — reading conditions never probes the device.
type deviceCondition struct {
	Type           string        `json:"type"`
	Status         string        `json:"status"` // "true", "false" or "unknown"
	Reason         string        `json:"reason"`
	Message        string        `json:"message"`
	LastTransition *time.Time    `json:"last_transition,omitempty"`
	LastProbe      *time.Time    `json:"last_probe,omitempty"`
	Action         *healthAction `json:"action,omitempty"`
}

const (
	condTrue    = "true"
	condFalse   = "false"
	condUnknown = "unknown"
)

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}

func (d *deployHandlers) handleDeviceConditions(w http.ResponseWriter, r *http.Request) {
	device, err := d.registry.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"device_id":  device.ID,
		"conditions": d.deviceConditions(device),
	})
}

func (d *deployHandlers) deviceConditions(device *fleet.Device) []deviceCondition {
	conditions := []deviceCondition{d.readyCondition(device), d.agentCondition(device), d.versionCondition(device), d.sshCondition(device), d.statsCondition(device)}
	return conditions
}

func (d *deployHandlers) readyCondition(device *fleet.Device) deviceCondition {
	cond := deviceCondition{Type: "Ready"}
	if device.Status == fleet.StatusOnline {
		cond.Status, cond.Reason = condTrue, "AgentConnected"
		cond.Message = "Agent session live"
		cond.LastProbe = timePtr(device.LastSeen)
		return cond
	}
	cond.Status = condFalse
	cond.Message = device.OfflineReason
	if cond.Message == "" {
		cond.Message = "No live agent session"
	}
	cond.Reason = errcode.AgentOffline
	if device.Deploy != nil && device.Deploy.Status == fleet.DeployStopped {
		cond.Reason = errcode.AgentStopped
	}
	since := device.LastSeen
	if device.OfflineSince != nil && !device.OfflineSince.IsZero() {
		since = *device.OfflineSince
	}
	cond.LastTransition = timePtr(since)
	cond.LastProbe = timePtr(device.LastSeen)
	if device.Deploy != nil && device.Deploy.Status == fleet.DeployStopped {
		cond.Action = deviceAction(actionDeviceStart, "Start agent", device.ID)
	} else {
		cond.Action = deviceAction(actionDeviceDiagnose, "Diagnose", device.ID)
	}
	return cond
}

func (d *deployHandlers) agentCondition(device *fleet.Device) deviceCondition {
	cond := deviceCondition{Type: "AgentManaged"}
	switch {
	case device.Master:
		cond.Status, cond.Reason = condTrue, "MasterLocalAgent"
		cond.Message = "Master agent on the local socket"
	case device.Deploy == nil:
		cond.Status, cond.Reason = condUnknown, errcode.NotDeployed
		cond.Message = "Not deployed by this master"
	default:
		cond.LastTransition = timePtr(device.Deploy.UpdatedAt)
		switch device.Deploy.Status {
		case fleet.DeployRunning:
			cond.Status, cond.Reason = condTrue, "AgentManaged"
			cond.Message = fmt.Sprintf("Managed by this master over SSH at %s@%s", device.Deploy.User, device.Deploy.Host)
		case fleet.DeployStopped:
			cond.Status, cond.Reason = condFalse, errcode.AgentStopped
			cond.Message = "Stopped on purpose"
			cond.Action = deviceAction(actionDeviceStart, "Start agent", device.ID)
		case fleet.DeployFailed:
			cond.Status, cond.Reason = condFalse, errcode.DeployFailed
			cond.Message = firstLine(device.Deploy.Error, maxIssueDetail)
			if cond.Message == "" {
				cond.Message = "Last install failed"
			}
			cond.Action = deviceAction(actionDeviceStart, "Start agent", device.ID)
		case fleet.DeployPending:
			cond.Status, cond.Reason = condUnknown, errcode.AgentInstallPending
			cond.Message = "Install still pending"
		default:
			cond.Status, cond.Reason = condUnknown, "DeployUnknown"
			cond.Message = "Deployment state " + device.Deploy.Status
		}
	}
	return cond
}

func (d *deployHandlers) versionCondition(device *fleet.Device) deviceCondition {
	cond := deviceCondition{Type: "AgentBuildCurrent"}
	if d.agentService == nil {
		cond.Status, cond.Reason, cond.Message = condUnknown, "NotChecked", "Agent not checked"
		return cond
	}
	arch, hash, connected := d.agentService.Build(device.ID)
	if !connected {
		cond.Status, cond.Reason, cond.Message = condUnknown, "AgentNotConnected", "Not checked: agent is not connected"
		return cond
	}
	if arch == "" || hash == "" {
		cond.Status, cond.Reason, cond.Message = condUnknown, "BuildNotReported", "The agent did not report which build it runs"
		if device.Deploy != nil {
			cond.Action = deviceAction(actionDeviceRestart, "Restart agent", device.ID)
		}
		return cond
	}
	if d.dist == nil {
		cond.Status, cond.Reason, cond.Message = condUnknown, "NotChecked", "Master has no agent builds to compare"
		return cond
	}
	wantHash, hasBuild := d.dist.Hash(arch)
	if !hasBuild {
		cond.Status, cond.Reason = condFalse, errcode.AgentBuildsMissing
		cond.Message = fmt.Sprintf("The master has no agent build for linux/%s", arch)
		return cond
	}
	if hash == wantHash {
		cond.Status, cond.Reason = condTrue, "AgentBuildCurrent"
		cond.Message = "Agent runs the master's build"
		return cond
	}
	cond.Status, cond.Reason = condFalse, "AgentBuildStale"
	cond.Message = "Agent runs an older build than the master"
	if device.Deploy != nil {
		cond.Action = deviceAction(actionDeviceRestart, "Restart agent", device.ID)
	}
	return cond
}

func (d *deployHandlers) sshCondition(device *fleet.Device) deviceCondition {
	cond := deviceCondition{Type: "SSHReachable"}
	if device.Master {
		cond.Status, cond.Reason, cond.Message = condUnknown, "NotApplicable", "The master device needs no SSH deployment"
		return cond
	}
	d.accessMu.Lock()
	entry, ok := d.access[device.ID]
	d.accessMu.Unlock()
	if !ok {
		cond.Status, cond.Reason, cond.Message = condUnknown, "NotCheckedYet", "Not checked yet; the Health page can check SSH access now"
		cond.Action = navigateAction("Open Health", "/health")
		return cond
	}
	cond.LastProbe = entry.CheckedAt
	cond.LastTransition = entry.CheckedAt
	if entry.Status == diagOK {
		cond.Status, cond.Reason = condTrue, "SSHReachable"
		cond.Message = "The master can log in over SSH to install or repair the agent"
		return cond
	}
	cond.Status = condFalse
	cond.Reason = "SSHUnreachable"
	cond.Message = "The master cannot reach this device over SSH"
	for _, line := range entry.Checks {
		if line.HiddenBy != "" {
			continue
		}
		if line.Status == diagCritical || line.Status == diagWarning {
			if line.Code != "" {
				cond.Reason = line.Code
			}
			cond.Message = line.Summary
			if line.Action != nil {
				cond.Action = line.Action
			}
			break
		}
	}
	if cond.Action == nil {
		cond.Action = deviceAction(actionDeviceDiagnose, "Diagnose", device.ID)
	}
	return cond
}

func (d *deployHandlers) statsCondition(device *fleet.Device) deviceCondition {
	cond := deviceCondition{Type: "StatsFresh"}
	if device.Stats != nil && !device.LastSeen.IsZero() {
		cond.Status, cond.Reason, cond.Message = condTrue, "StatsReported", "Recent stats reported"
		cond.LastProbe = timePtr(device.LastSeen)
		return cond
	}
	cond.Status, cond.Reason, cond.Message = condUnknown, "NoStats", "No recent stats from this device"
	return cond
}

// deviceEvent is one aggregated entry on a device's timeline, shaped
// like a Kubernetes Event. Sources are derived at read time from the
// action store, jobs, deployments and check results — no new table.
type deviceEvent struct {
	Type    string        `json:"type"` // "Normal" or "Warning"
	Reason  string        `json:"reason"`
	Message string        `json:"message"`
	Source  string        `json:"source"`
	FirstAt time.Time     `json:"first_at"`
	LastAt  time.Time     `json:"last_at"`
	Count   int           `json:"count"`
	Action  *healthAction `json:"action,omitempty"`
}

const maxDeviceEvents = 50

func (d *deployHandlers) handleDeviceEvents(w http.ResponseWriter, r *http.Request) {
	device, err := d.registry.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	events := d.deviceEvents(r, device)
	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"device_id": device.ID,
		"events":    events,
	})
}

func (d *deployHandlers) deviceEvents(r *http.Request, device *fleet.Device) []deviceEvent {
	ctx := r.Context()
	events := []deviceEvent{}

	if d.actionStore != nil {
		if actions, err := d.actionStore.Recent(ctx, device.ID, 20); err == nil {
			for _, a := range actions {
				evType := "Normal"
				reason := string(a.Kind)
				message := reason
				if a.From != "" || a.To != "" {
					message = fmt.Sprintf("%s: %s → %s", a.Kind, a.From, a.To)
				}
				if a.Result == "failed" {
					evType = "Warning"
					reason = string(a.Kind) + "_failed"
					message = fmt.Sprintf("%s failed", a.Kind)
					if a.Error != "" {
						message += ": " + firstLine(a.Error, maxIssueDetail)
					}
				}
				events = append(events, deviceEvent{
					Type: evType, Reason: reason, Message: message, Source: "device-actions",
					FirstAt: a.CreatedAt, LastAt: a.CreatedAt, Count: 1,
				})
			}
		}
	}

	if d.agentService != nil {
		if problemJobs, err := d.agentService.ProblemJobsForDevice(device.ID, 10); err == nil {
			for _, job := range problemJobs {
				reason := errcode.TaskFailed
				if job.Status == jobs.JobAbandoned {
					reason = errcode.TaskAbandoned
				}
				message := strings.TrimSpace(job.Command)
				if job.Error != "" {
					message += " — " + firstLine(job.Error, maxJobDetail)
				}
				events = append(events, deviceEvent{
					Type: "Warning", Reason: reason, Message: message, Source: "jobs",
					FirstAt: job.CreatedAt, LastAt: job.CreatedAt, Count: 1,
					Action: navigateAction("View task", "/devices/"+device.ID+"/jobs?job="+job.ID),
				})
			}
		}
	}

	if d.registry != nil {
		if failed, err := d.registry.FailedDeployments(); err == nil {
			for _, dep := range failed {
				if dep.DeviceID != device.ID {
					continue
				}
				events = append(events, deviceEvent{
					Type: "Warning", Reason: errcode.DeployFailed,
					Message: firstLine(dep.Error, maxIssueDetail), Source: "deployment",
					FirstAt: dep.UpdatedAt, LastAt: dep.UpdatedAt, Count: 1,
					Action: deviceAction(actionDeviceDiagnose, "Diagnose", device.ID),
				})
			}
		}
	}

	if device.Status != fleet.StatusOnline && device.OfflineSince != nil && !device.OfflineSince.IsZero() {
		message := device.OfflineReason
		if message == "" {
			message = "Agent disconnected"
		}
		events = append(events, deviceEvent{
			Type: "Warning", Reason: errcode.AgentOffline, Message: message, Source: "fleet",
			FirstAt: *device.OfflineSince, LastAt: *device.OfflineSince, Count: 1,
			Action: deviceAction(actionDeviceDiagnose, "Diagnose", device.ID),
		})
	}

	if d.checkStore != nil {
		if results, err := d.checkStore.LatestForAllDevices(ctx); err == nil {
			for _, result := range results {
				if result.DeviceID != device.ID || result.Stale {
					continue
				}
				if result.Status != checks.StatusCritical && result.Status != checks.StatusWarning {
					continue
				}
				events = append(events, deviceEvent{
					Type: "Warning", Reason: result.CheckID, Message: result.Summary, Source: "checks",
					FirstAt: result.RanAt, LastAt: result.RanAt, Count: 1,
				})
			}
		}
	}

	sort.SliceStable(events, func(i, j int) bool { return events[i].LastAt.After(events[j].LastAt) })
	if len(events) > maxDeviceEvents {
		events = events[:maxDeviceEvents]
	}
	if events == nil {
		events = []deviceEvent{}
	}
	return events
}
