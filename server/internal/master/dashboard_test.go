package master

import (
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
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

func TestSortIssues(t *testing.T) {
	now := time.Now()
	issues := []dashboardIssue{
		{ID: "warning-new", Severity: "warning", since: now},
		{ID: "error-new", Severity: "error", since: now},
		{ID: "warning-old", Severity: "warning", since: now.Add(-time.Hour)},
		{ID: "error-old", Severity: "error", since: now.Add(-time.Hour)},
		{ID: "info", Severity: "info", since: now.Add(-2 * time.Hour)},
	}
	sortIssues(issues)

	want := []string{"error-old", "error-new", "warning-old", "warning-new", "info"}
	for i, id := range want {
		if issues[i].ID != id {
			t.Fatalf("issues[%d].ID = %q, want %q (all: %+v)", i, issues[i].ID, id, issues)
		}
	}
}
