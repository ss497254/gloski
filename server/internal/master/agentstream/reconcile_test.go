package agentstream

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/proto/agentv1"
)

func TestReconcileKeepsJobsWhenStatusCannotBeRead(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	jobStore, err := jobs.NewStore(db, filepath.Join(t.TempDir(), "job-logs"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{jobs: jobStore}
	job, err := svc.jobs.CreateRun("dev", "long-running", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.jobs.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	resumes := svc.reconcileJobs("dev", []*agentv1.JobState{{Id: job.ID}}, "agent restarted")
	if len(resumes) != 1 {
		t.Fatalf("resumes = %d, want 1", len(resumes))
	}
	if resumes[0].GetForget() {
		t.Fatal("a job whose status could not be read was forgotten")
	}
}

// A job missing after the agent was away past the grace period was stopped by
// the agent itself; the recorded reason says so in plain words.
func TestAbandonReasonNamesAnUnreachableMaster(t *testing.T) {
	svc := &Service{}
	svc.masterGraceSec.Store(300)
	if got := svc.abandonReason(time.Now().Add(-10 * time.Minute)); !strings.HasPrefix(got, "agent exited: away from the master") {
		t.Fatalf("reason after 10 minutes away = %q", got)
	}
	if got := svc.abandonReason(time.Now().Add(-time.Minute)); got != "agent restarted" {
		t.Fatalf("reason after 1 minute away = %q", got)
	}
	if got := svc.abandonReason(time.Time{}); got != "agent restarted" {
		t.Fatalf("reason for a new device = %q", got)
	}
}
