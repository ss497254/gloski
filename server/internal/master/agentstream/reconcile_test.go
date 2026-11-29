package agentstream

import (
	"path/filepath"
	"testing"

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

	svc := &Service{jobs: jobs.NewStore(db)}
	job, err := svc.jobs.Create("dev", "long-running", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.jobs.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	resumes := svc.reconcileJobs("dev", []*agentv1.JobState{{Id: job.ID}})
	if len(resumes) != 1 {
		t.Fatalf("resumes = %d, want 1", len(resumes))
	}
	if resumes[0].GetForget() {
		t.Fatal("a job whose status could not be read was forgotten")
	}
}
