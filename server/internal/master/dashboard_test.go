package master

import (
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/system"
)

func TestDeploymentIssueUsesConnectEvidence(t *testing.T) {
	dep := fleet.Deployment{
		ID:          "deploy-1",
		Name:        "ct",
		Status:      fleet.DeployFailed,
		MasterURL:   "http://old.example:9090",
		Error:       "agent installed but not connected",
		ConnectDiag: `{"master_url":"http://new.example:9090","agent_alive":false,"dial_error":"dial tcp: connection refused","log_tail":"boom"}`,
	}
	issue := deploymentIssue(dep)
	if issue.Evidence == nil {
		t.Fatal("evidence was not attached to the issue")
	}
	if issue.Evidence.MasterURL != "http://new.example:9090" {
		t.Fatalf("evidence master URL = %q", issue.Evidence.MasterURL)
	}
	if !strings.Contains(issue.Detail, "http://old.example:9090") || !strings.Contains(issue.Detail, "http://new.example:9090") {
		t.Fatalf("detail = %q, want both master URLs", issue.Detail)
	}
	if strings.Contains(issue.Advice, "Expand the issue") {
		t.Fatalf("advice points at a control the dashboard does not have: %q", issue.Advice)
	}

	broken := dep
	broken.ConnectDiag = "not json"
	if got := deploymentIssue(broken); got.Evidence != nil {
		t.Fatalf("invalid evidence produced %+v", got.Evidence)
	}
}

func TestIssuesCarryReasonAndAction(t *testing.T) {
	now := time.Now().UTC()
	dep := fleet.Deployment{ID: "d1", Name: "ct", DeviceID: "dev-1", Error: "install failed"}
	issue := deploymentIssue(dep)
	if issue.Reason != errcode.DeployFailed || issue.Action == nil || issue.Action.Kind != actionDeviceDiagnose || issue.Action.DeviceID != "dev-1" {
		t.Fatalf("deployment issue = %+v action=%+v", issue, issue.Action)
	}
	dep.Error = "SSH host key changed"
	if got := deploymentIssue(dep); got.Action == nil || got.Action.Kind != actionDeviceTrust {
		t.Fatalf("host-key issue action = %+v, want trust", got.Action)
	}

	stopped := &fleet.Device{
		ID: "dev-1", Name: "ct", Status: fleet.StatusOffline, CreatedAt: now, LastSeen: now,
		OfflineSince: &now, OfflineReason: "agent stopped",
		Deploy: &fleet.Deployment{Status: fleet.DeployStopped},
		Stats:  &system.Stats{CPU: system.CPUStats{UsagePercent: 99}},
	}
	issues := deviceIssues(stopped)
	byReason := map[string]dashboardIssue{}
	for _, got := range issues {
		if got.Action == nil || !healthActionKinds[got.Action.Kind] {
			t.Fatalf("issue %q has no known action: %+v", got.ID, got)
		}
		if got.Since.IsZero() {
			t.Fatalf("issue %q has no since", got.ID)
		}
		byReason[got.Reason] = got
	}
	if got := byReason[errcode.AgentStopped]; got.Action.Kind != actionDeviceStart {
		t.Fatalf("stopped issue action = %+v, want start", got.Action)
	}
	if got := byReason[errcode.HighCPU]; got.Action.Target != "/devices/dev-1#processes" {
		t.Fatalf("cpu issue action = %+v, want processes link", got.Action)
	}
}

func TestSortIssues(t *testing.T) {
	now := time.Now()
	issues := []dashboardIssue{
		{ID: "warning-new", Severity: "warning", Since: now},
		{ID: "error-new", Severity: "error", Since: now},
		{ID: "warning-old", Severity: "warning", Since: now.Add(-time.Hour)},
		{ID: "error-old", Severity: "error", Since: now.Add(-time.Hour)},
		{ID: "info", Severity: "info", Since: now.Add(-2 * time.Hour)},
	}
	sortIssues(issues)

	want := []string{"error-old", "error-new", "warning-old", "warning-new", "info"}
	for i, id := range want {
		if issues[i].ID != id {
			t.Fatalf("issues[%d].ID = %q, want %q (all: %+v)", i, issues[i].ID, id, issues)
		}
	}
}
