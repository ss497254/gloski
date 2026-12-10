package master

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/tailnet"
)

// dashboardHandlers owns fleet health aggregation, dashboard issue generation,
// and master node self-testing.
type dashboardHandlers struct {
	registry     *fleet.Registry
	agentService *agentstream.Service
	checkStore   func() *checks.Store
	startedAt    time.Time
	touchStats   func()
	dataDir      string
	masterDBPath string
	db           *database.Database
	dist         *agentdist.Dist
	maintenance  func() (time.Time, error)
	logReady     func() bool
	agentAddrs   func() []string
	agentURL     func() (string, error)
	// agentOverride is the explicit agent URL from Settings, or "".
	agentOverride func() string
	agentPort     int
	installer     *provisioning.Installer
	tailnetClient *tailnet.Client
	ctx           context.Context

	samplesMu      sync.Mutex
	runtimeSamples []runtimeSample
}

const (
	highCPUPercent    = 85
	highMemoryPercent = 90
	maxIssueDetail    = 140
	maxJobDetail      = 120
	jobIssueLimit     = 10
)

type dashboardIssue struct {
	ID       string                        `json:"id"`
	Severity string                        `json:"severity"`
	Title    string                        `json:"title"`
	Detail   string                        `json:"detail"`
	Advice   string                        `json:"advice,omitempty"`
	Reason   string                        `json:"reason,omitempty"`
	Action   *healthAction                 `json:"action,omitempty"`
	DeviceID string                        `json:"device_id,omitempty"`
	Evidence *provisioning.ConnectEvidence `json:"evidence,omitempty"`
	// Since is when the underlying fact first held (offline since, job
	// created, deployment updated). It also sorts oldest-first.
	Since time.Time `json:"since,omitempty"`
}

// issueSpec is the field set every dashboard issue starts from; newIssue
// stamps it into a dashboardIssue so each issue site stays a one-liner.
type issueSpec struct {
	id       string
	severity string
	title    string
	detail   string
	advice   string
	reason   string
	action   *healthAction
	deviceID string
	since    time.Time
}

func newIssue(spec issueSpec) dashboardIssue {
	return dashboardIssue{
		ID:       spec.id,
		Severity: spec.severity,
		Title:    spec.title,
		Detail:   spec.detail,
		Advice:   spec.advice,
		Reason:   spec.reason,
		Action:   spec.action,
		DeviceID: spec.deviceID,
		Since:    spec.since,
	}
}

// issueRank puts errors before warnings before informational notes. The UI
// shows the first items, so the most actionable ones must come first.
func issueRank(severity string) int {
	switch severity {
	case "error":
		return 0
	case "warning":
		return 1
	default:
		return 2
	}
}

func sortIssues(issues []dashboardIssue) {
	sort.SliceStable(issues, func(i, j int) bool {
		if rankI, rankJ := issueRank(issues[i].Severity), issueRank(issues[j].Severity); rankI != rankJ {
			return rankI < rankJ
		}
		return issues[i].Since.Before(issues[j].Since)
	})
}

// deploymentIssue turns one failed deployment into a dashboard issue. When the
// master collected a connect bundle, its most useful line replaces the plain
// install error so the dashboard shows why the agent did not connect.
func deploymentIssue(deployment fleet.Deployment) dashboardIssue {
	action := navigateAction("Open devices", "/devices")
	advice := "Diagnose names the first broken link between the master and the agent."
	if deployment.DeviceID != "" {
		action = deviceAction(actionDeviceDiagnose, "Diagnose", deployment.DeviceID)
		if strings.Contains(strings.ToLower(deployment.Error), "host key changed") {
			action = deviceAction(actionDeviceTrust, "Trust new key", deployment.DeviceID)
			advice = "The device presented a new SSH host key; accepting it lets the master log in again."
		}
	} else {
		advice = "The detail shows the agent's configured URL and error; Diagnostics has the full log. Redeploy from the dashboard."
	}
	issue := newIssue(issueSpec{
		id:       "deploy-" + deployment.ID,
		severity: "error",
		title:    "Deployment failed",
		detail:   fmt.Sprintf("%s: %s", deployment.Name, firstLine(deployment.Error, maxIssueDetail)),
		advice:   advice,
		reason:   errcode.DeployFailed,
		action:   action,
		deviceID: deployment.DeviceID,
		since:    deployment.UpdatedAt,
	})
	if deployment.ConnectDiag == "" {
		return issue
	}
	var evidence provisioning.ConnectEvidence
	if err := json.Unmarshal([]byte(deployment.ConnectDiag), &evidence); err != nil {
		return issue
	}
	issue.Evidence = &evidence
	switch {
	case evidence.MasterURL != "" && evidence.MasterURL != deployment.MasterURL:
		issue.Detail = fmt.Sprintf("%s: configured master URL %s, agent dials %s", deployment.Name, deployment.MasterURL, evidence.MasterURL)
	case evidence.DialError != "":
		issue.Detail = fmt.Sprintf("%s: %s", deployment.Name, firstLine(evidence.DialError, maxIssueDetail))
	case evidence.CollectError != "":
		issue.Detail = fmt.Sprintf("%s: %s", deployment.Name, firstLine(evidence.CollectError, maxIssueDetail))
	}
	return issue
}

// deviceIssues lists one device's dashboard issues: offline, high CPU, high
// memory. A healthy device contributes none.
func deviceIssues(device *fleet.Device) []dashboardIssue {
	var issues []dashboardIssue
	processesAction := navigateAction("View processes", "/devices/"+device.ID+"#processes")
	if device.Status != fleet.StatusOnline {
		since := device.LastSeen
		if device.OfflineSince != nil && !device.OfflineSince.IsZero() {
			since = *device.OfflineSince
		}
		if since.IsZero() {
			since = device.CreatedAt
		}
		detail := fmt.Sprintf("%s has not sent a heartbeat recently", device.Name)
		if device.OfflineReason != "" {
			detail = fmt.Sprintf("%s is offline: %s", device.Name, firstLine(device.OfflineReason, maxIssueDetail))
		}
		action := deviceAction(actionDeviceDiagnose, "Diagnose", device.ID)
		advice := "Diagnose finds the first broken link between the master and the agent."
		reason := errcode.AgentOffline
		if device.Deploy != nil && device.Deploy.Status == fleet.DeployStopped {
			action = deviceAction(actionDeviceStart, "Start agent", device.ID)
			advice = "The agent is stopped on purpose; starting it reconnects the device."
			reason = errcode.AgentStopped
		}
		issues = append(issues, newIssue(issueSpec{
			id: "offline-" + device.ID, severity: "warning", title: "Device offline",
			detail: detail, advice: advice, reason: reason,
			action: action, deviceID: device.ID, since: since,
		}))
	}
	if device.Stats != nil {
		if device.Stats.CPU.UsagePercent > highCPUPercent {
			issues = append(issues, newIssue(issueSpec{
				id: "cpu-" + device.ID, severity: "warning", title: "High CPU usage",
				detail: fmt.Sprintf("%s is at %.0f%% CPU", device.Name, device.Stats.CPU.UsagePercent),
				advice: "The top processes are listed on the device page; kill the one using the CPU.",
				reason: errcode.HighCPU, action: processesAction, deviceID: device.ID, since: device.LastSeen,
			}))
		}
		if device.Stats.Memory.UsedPercent > highMemoryPercent {
			issues = append(issues, newIssue(issueSpec{
				id: "memory-" + device.ID, severity: "warning", title: "High memory usage",
				detail: fmt.Sprintf("%s is at %.0f%% memory", device.Name, device.Stats.Memory.UsedPercent),
				advice: "The top processes are listed on the device page; a stuck task may need to be stopped.",
				reason: errcode.HighMemory, action: processesAction, deviceID: device.ID, since: device.LastSeen,
			}))
		}
	}
	return issues
}

// problemJobIssue turns one failed or abandoned job into a dashboard issue.
func problemJobIssue(job jobs.Job) dashboardIssue {
	severity := "error"
	reason := errcode.TaskFailed
	advice := "Its log shows why it ended; run it again from there once the cause is fixed."
	if job.Status == jobs.JobAbandoned {
		severity = "warning"
		reason = errcode.TaskAbandoned
		advice = "The agent disappeared while this task was running. Diagnose the device, then run it again."
	}
	detail := strings.TrimSpace(job.Command)
	if job.Error != "" {
		detail += " — " + firstLine(job.Error, maxJobDetail)
	}
	return newIssue(issueSpec{
		id: "job-" + job.ID, severity: severity, title: "Task did not finish",
		detail: detail, advice: advice, reason: reason,
		action: navigateAction("View task", "/devices/"+job.DeviceID+"/jobs?job="+job.ID), deviceID: job.DeviceID, since: job.CreatedAt,
	})
}

func (d *dashboardHandlers) handleDashboard(w http.ResponseWriter, r *http.Request) {
	d.touchStats()
	list, err := d.registry.List()
	if err != nil {
		httpapi.InternalError(w, "failed to load dashboard", err.Error())
		return
	}
	if list == nil {
		list = []fleet.Device{}
	}

	online := 0
	masterConnected := false
	masterID := ""
	issues := []dashboardIssue{}
	for i := range list {
		device := &list[i]
		if device.Master {
			masterID = device.ID
			if d.agentService.Connected(device.ID) {
				masterConnected = true
			}
		}
		if device.Status == fleet.StatusOnline {
			online++
		}
		issues = append(issues, deviceIssues(device)...)
	}

	if !masterConnected {
		masterAction := navigateAction("Open devices", "/devices")
		if masterID != "" {
			masterAction = navigateAction("Open master device", "/devices/"+masterID)
		}
		issues = append(issues, newIssue(issueSpec{
			id: "master-agent", severity: "error", title: "Master agent not connected",
			detail: "The agent on the master device has no live gRPC session",
			advice: "The master's own agent carries every session. Restarting the master restarts it; the log shows why it stopped.",
			reason: errcode.MasterAgentDown, action: masterAction, deviceID: masterID, since: d.startedAt,
		}))
	}

	failed, err := d.registry.FailedDeployments()
	if err != nil {
		logger.Warn("Dashboard could not load deployments: %v", err)
	} else {
		for _, deployment := range failed {
			issues = append(issues, deploymentIssue(deployment))
		}
	}

	problemJobs, err := d.agentService.ProblemJobs(jobIssueLimit)
	if err != nil {
		logger.Warn("Dashboard could not load problem jobs: %v", err)
	} else {
		for _, job := range problemJobs {
			issues = append(issues, problemJobIssue(job))
		}
	}

	recentJobs, err := d.agentService.RecentJobs(jobIssueLimit)
	if err != nil {
		logger.Warn("Dashboard could not load recent jobs: %v", err)
		recentJobs = []jobs.Job{}
	}

	matrixResults, err := d.checkStore().LatestForAllDevices(r.Context())
	if err != nil {
		logger.Warn("Dashboard could not load check results: %v", err)
		matrixResults = []checks.Result{}
		issues = append(issues, newIssue(issueSpec{
			id: "check-results-unavailable", severity: "warning", title: "Check results unavailable",
			detail: "The saved check results could not be read: " + firstLine(err.Error(), maxIssueDetail),
			advice: "The check matrix is empty until the master can read its results again.",
			reason: errcode.CheckResultsUnavailable,
			action: logsAction("View logs", errcode.CheckResultsUnavailable),
			since:  time.Now(),
		}))
	}

	problemsByDevice, err := d.agentService.ProblemCountsByDevice(r.Context())
	if err != nil {
		logger.Warn("Dashboard could not count problem jobs: %v", err)
		problemsByDevice = map[string]int{}
	}

	matrix := buildCheckMatrix(list, matrixResults, problemsByDevice)
	sortIssues(issues)

	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"devices":      len(list),
		"online":       online,
		"offline":      len(list) - online,
		"verdict":      matrixVerdict(matrix, issues),
		"issues":       issues,
		"check_matrix": matrix,
		"recent_jobs":  recentJobs,
		"generated_at": time.Now().UTC(),
	})
}

func firstLine(value string, max int) string {
	value = strings.TrimSpace(strings.SplitN(value, "\n", 2)[0])
	if len(value) > max {
		return value[:max] + "…"
	}
	return value
}
