package master

import (
	"strings"

	"github.com/ss497254/gloski/internal/fleet"
)

// healthAction is the one fix a health row offers, rendered as a real
// button next to the advice instead of prose pointing at another page.
// Kinds are a closed set the dashboard executes with existing client
// calls; Target carries the route, job, setting key or command the kind
// needs. A row that cannot offer a fix in the dashboard (restart the
// master binary, free disk space) links to logs or copies the exact
// command — it never pretends to run something on the master host.
type healthAction struct {
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	DeviceID string `json:"device_id,omitempty"`
	Target   string `json:"target,omitempty"`
}

const (
	actionNavigate       = "navigate"
	actionDeviceStart    = "device_start"
	actionDeviceRestart  = "device_restart"
	actionDeviceTrust    = "device_trust"
	actionDeviceDiagnose = "device_diagnose"
	actionSettingEdit    = "setting_edit"
	actionMaintenanceRun = "maintenance_run"
	actionCopyCommand    = "copy_command"
	actionOpenLogs       = "open_logs"
	actionProbeRun       = "probe_run"
)

var healthActionKinds = map[string]bool{
	actionNavigate: true, actionDeviceStart: true, actionDeviceRestart: true,
	actionDeviceTrust: true, actionDeviceDiagnose: true, actionSettingEdit: true,
	actionMaintenanceRun: true, actionCopyCommand: true, actionOpenLogs: true,
	actionProbeRun: true,
}

func navigateAction(label, target string) *healthAction {
	return &healthAction{Label: label, Kind: actionNavigate, Target: target}
}

func deviceAction(kind, label, deviceID string) *healthAction {
	return &healthAction{Label: label, Kind: kind, DeviceID: deviceID}
}

func logsAction(label, code string) *healthAction {
	return &healthAction{Label: label, Kind: actionOpenLogs, Target: "/logs?code=" + code}
}

func settingAction(label, key string) *healthAction {
	return &healthAction{Label: label, Kind: actionSettingEdit, Target: key}
}

func copyAction(label, command string) *healthAction {
	return &healthAction{Label: label, Kind: actionCopyCommand, Target: command}
}

// attachDiagnosisActions gives the first failing diagnosis step the
// button its advice names ("Press Start agent…", "Press Trust new
// key…"), so the dialog itself can act instead of only describing.
func attachDiagnosisActions(result *diagnosis, device *fleet.Device) {
	if device == nil || len(result.Steps) == 0 {
		return
	}
	for i := range result.Steps {
		step := &result.Steps[i]
		if step.Status != diagWarning && step.Status != diagCritical {
			continue
		}
		advice := step.Advice
		// Lifecycle buttons only work where the master manages the agent
		// over SSH; a hand-started agent has no deployment to act on.
		canAct := device.Deploy != nil
		switch {
		case canAct && strings.Contains(advice, "Trust new key"):
			step.Action = deviceAction(actionDeviceTrust, "Trust new key", device.ID)
		case canAct && strings.Contains(advice, "Restart agent"):
			step.Action = deviceAction(actionDeviceRestart, "Restart agent", device.ID)
		case canAct && strings.Contains(advice, "Start agent"):
			step.Action = deviceAction(actionDeviceStart, "Start agent", device.ID)
		case strings.Contains(advice, "make build"):
			step.Action = copyAction("Copy: make build", "make build")
		case strings.Contains(advice, "GLOSKI_MASTER_AGENT_GRPC_URL"):
			step.Action = settingAction("Edit agent address", "agent_grpc_url")
		case strings.Contains(advice, "Remove and redeploy"):
			step.Action = navigateAction("Open devices", "/devices")
		}
		if step.Action != nil {
			return // one fix per diagnosis: the first broken link's
		}
	}
}
