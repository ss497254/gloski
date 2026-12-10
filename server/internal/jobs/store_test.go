package jobs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

func TestResumeReportsDatabaseErrors(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := newTestStore(t, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Resume("device-1", "any-job"); err == nil {
		t.Fatal("Resume() on a closed database must report the error")
	}
}

func TestStoreLifecycle(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := newTestStore(t, db)

	job, err := store.CreateRun("device-1", "echo hello", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendLogDelta(job.ID, 1, []byte("hello\nworld\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := store.Finish(job.ID, 0, "", false); err != nil {
		t.Fatal(err)
	}

	stored, err := store.Get(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Status != JobFinished || stored.StartedAt.IsZero() || stored.FinishedAt.IsZero() {
		t.Fatalf("unexpected job: %+v", stored)
	}

	logs, err := store.Logs(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 2 || logs[0] != "hello" || logs[1] != "world" {
		t.Fatalf("logs = %q", logs)
	}

	jobs, err := store.List("device-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("jobs = %d", len(jobs))
	}
}

func TestPendingJobHasNoReportedStartOrFinish(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	job, err := store.CreateRun("device-1", "echo hello", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := store.Get(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.StartedAt.IsZero() || !stored.FinishedAt.IsZero() {
		t.Fatalf("pending job invented timestamps: started=%v finished=%v", stored.StartedAt, stored.FinishedAt)
	}
	if stored.CreatedAt.IsZero() {
		t.Fatal("created_at was lost")
	}
}

func TestSplitUTF8Edge(t *testing.T) {
	cases := []struct {
		in       string
		text     string
		heldBack string
	}{
		{"plain", "plain", ""},
		{"a\xc3", "a", "\xc3"},
		{"a\xe2\x82", "a", "\xe2\x82"},
		{"\xc3\xa9b", "\xc3\xa9b", ""},
	}
	for _, tc := range cases {
		text, held := splitUTF8Edge([]byte(tc.in))
		if string(text) != tc.text || string(held) != tc.heldBack {
			t.Errorf("splitUTF8Edge(%q) = (%q, %q), want (%q, %q)", tc.in, text, held, tc.text, tc.heldBack)
		}
	}
}

func TestLogDeltaAcrossSplitRune(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	job, err := store.CreateRun("device-1", "unicode", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}

	first, err := store.AppendLogDelta(job.ID, 1, append([]byte("a"), 0xC3), false)
	if err != nil {
		t.Fatal(err)
	}
	if first == nil || first.Data != "a" || first.StartOffset != 0 || first.EndOffset != 1 {
		t.Fatalf("first delta = %+v, want \"a\" over [0,1)", first)
	}
	second, err := store.AppendLogDelta(job.ID, 2, append([]byte{0xA9}, []byte("b")...), false)
	if err != nil {
		t.Fatal(err)
	}
	if second == nil || second.Data != "éb" || second.StartOffset != 1 || second.EndOffset != 4 {
		t.Fatalf("second delta = %+v, want \"éb\" over [1,4)", second)
	}
	if logs, err := store.Logs(job.ID); err != nil || len(logs) != 1 || logs[0] != "aéb" {
		t.Fatalf("stored log = %v, %v; want aéb", logs, err)
	}
	page, err := store.LogPage(job.ID, "tail", 0, 1024)
	if err != nil || page.Text != "aéb" {
		t.Fatalf("log page = %+v, %v; want aéb", page, err)
	}
}

func TestStoreTerminalStates(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	status := func(id string) string {
		job, err := store.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		return job.Status
	}
	start := func(device string) string {
		job, err := store.CreateRun(device, "sleep 60", "", "", "adhoc")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunning(job.ID); err != nil {
			t.Fatal(err)
		}
		return job.ID
	}

	// A cancelled job is stopped, not failed, even though the shell was killed.
	stopped := start("device-1")
	if err := store.Finish(stopped, -1, "signal: terminated", true); err != nil {
		t.Fatal(err)
	}
	if got := status(stopped); got != JobStopped {
		t.Fatalf("cancelled job status = %s, want %s", got, JobStopped)
	}

	// After a reconnect, a job the agent no longer holds is abandoned while
	// one it still holds keeps running. A late result does not rewrite the
	// abandoned one.
	orphan := start("device-1")
	kept := start("device-1")
	if _, err := store.AbandonMissingIDs("device-1", map[string]bool{kept: true}, "agent restarted"); err != nil {
		t.Fatal(err)
	}
	if got := status(kept); got != JobRunning {
		t.Fatalf("held job status = %s, want %s", got, JobRunning)
	}
	if err := store.Finish(orphan, 0, "", false); err != nil {
		t.Fatal(err)
	}
	if got := status(orphan); got != JobAbandoned {
		t.Fatalf("orphaned job status = %s, want %s", got, JobAbandoned)
	}
	if got := status(stopped); got != JobStopped {
		t.Fatalf("reconciliation changed a finished job to %s", got)
	}

	// Forgetting a device removes its jobs and logs but not another device's.
	other := start("device-2")
	if _, err := store.AppendLogDelta(orphan, 1, []byte("x\n"), false); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDevice("device-1"); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := store.List("device-1"); len(jobs) != 0 {
		t.Fatalf("device-1 still has %d jobs", len(jobs))
	}
	if logs, _ := store.Logs(orphan); len(logs) != 0 {
		t.Fatalf("device-1 logs survived: %v", logs)
	}
	if got := status(other); got != JobRunning {
		t.Fatalf("device-2 job status = %s, want %s", got, JobRunning)
	}
}

func TestDeleteDeviceClearsDeviceActions(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	if _, err := db.DB().Exec(`
		INSERT INTO device_actions (id, device_id, kind, result, created_at)
		VALUES ('action-1', 'device-1', 'restart', 'ok', datetime('now'))`); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteDevice("device-1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"device_actions"} {
		var count int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE device_id = 'device-1'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("%s still has %d rows for device-1", table, count)
		}
	}
}

func TestStoreLogCap(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	job, err := store.CreateRun("device-1", "chatty task", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}

	chunk := bytes.Repeat([]byte("x"), 6<<20)
	if _, err := store.AppendLogDelta(job.ID, 1, chunk, false); err != nil {
		t.Fatal(err)
	}
	// This chunk crosses the limit and is replaced by one notice.
	if _, err := store.AppendLogDelta(job.ID, 2, chunk, false); err != nil {
		t.Fatal(err)
	}
	// Further output is dropped, but its sequence still advances.
	if _, err := store.AppendLogDelta(job.ID, 3, []byte("after the cap\n"), false); err != nil {
		t.Fatal(err)
	}

	combined := strings.Join(mustLogs(t, store, job.ID), "|")
	if count := strings.Count(combined, "truncated after 10 MB"); count != 1 {
		t.Errorf("truncation notice appears %d times, want once", count)
	}
	if strings.Contains(combined, "after the cap") {
		t.Error("output after the cap was stored")
	}

	var total int64
	total = logFileSize(t, store, job.ID)
	if total > maxJobLogBytes {
		t.Errorf("stored %d log bytes, want at most %d", total, maxJobLogBytes)
	}
	if acked, _, err := store.Resume("device-1", job.ID); err != nil || acked != 3 {
		t.Errorf("resume sequence = %d, want 3", acked)
	}

	// Boundary test: filling right up to the notice reserve keeps total <= maxJobLogBytes.
	boundaryJob, err := store.CreateRun("device-1", "exact cap", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	_ = store.MarkRunning(boundaryJob.ID)
	fill := bytes.Repeat([]byte("a"), int(maxJobLogBytes)-len(truncationNotice))
	if _, err := store.AppendLogDelta(boundaryJob.ID, 1, fill, false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendLogDelta(boundaryJob.ID, 2, []byte("b"), false); err != nil {
		t.Fatal(err)
	}
	var boundaryTotal int64
	boundaryTotal = logFileSize(t, store, boundaryJob.ID)
	if boundaryTotal != maxJobLogBytes {
		t.Errorf("boundary total = %d, want %d", boundaryTotal, maxJobLogBytes)
	}
}

func TestStorePruneFinished(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)

	create := func(command string, finish bool) *Job {
		t.Helper()
		job, err := store.CreateRun("device-1", command, "", "", "adhoc")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunning(job.ID); err != nil {
			t.Fatal(err)
		}
		if finish {
			if _, err := store.AppendLogDelta(job.ID, 1, []byte("output\n"), false); err != nil {
				t.Fatal(err)
			}
			if err := store.Finish(job.ID, 0, "", false); err != nil {
				t.Fatal(err)
			}
		}
		return job
	}

	old := create("old", true)
	recent := create("recent", true)
	running := create("running", false)

	cutoff := time.Now().Add(-JobRetention)
	if _, err := store.db.Exec(`UPDATE agent_jobs SET finished_at = ? WHERE id = ?`, cutoff.Add(-24*time.Hour), old.ID); err != nil {
		t.Fatal(err)
	}

	removed, err := store.PruneFinished(cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed %d jobs, want 1", removed)
	}
	if _, err := store.Get(old.ID); err == nil {
		t.Error("old job survived the prune")
	}
	if logs := mustLogs(t, store, old.ID); len(logs) != 0 {
		t.Errorf("old job logs survived: %v", logs)
	}
	if _, err := store.Get(recent.ID); err != nil {
		t.Errorf("recent job was removed: %v", err)
	}
	if _, err := store.Get(running.ID); err != nil {
		t.Errorf("running job was removed: %v", err)
	}
}

func mustLogs(t *testing.T, store *Store, id string) []string {
	t.Helper()
	logs, err := store.Logs(id)
	if err != nil {
		t.Fatal(err)
	}
	return logs
}

func TestStoreOutputSequencing(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	job, err := store.CreateRun("device-1", "long task", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}
	add := func(seq uint64, text string) {
		t.Helper()
		if _, err := store.AppendLogDelta(job.ID, seq, []byte(text), false); err != nil {
			t.Fatal(err)
		}
	}

	add(1, "one\n")
	add(2, "two\n")
	// A reconnect replays from the last acknowledged chunk; repeats are dropped.
	add(1, "one\n")
	add(2, "two\n")
	add(3, "three\n")
	if acked, active, err := store.Resume("device-1", job.ID); err != nil || acked != 3 || !active {
		t.Fatalf("Resume = (%d, %v, %v), want (3, true, nil)", acked, active, err)
	}
	logs, err := store.Logs(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(logs, "|"); got != "one|two|three" {
		t.Fatalf("logs after replay = %q", got)
	}

	// The agent's replay buffer overflowed during a long outage: chunks 4-6
	// are gone, and the log says so instead of silently joining the pieces.
	add(7, "seven\n")
	logs, _ = store.Logs(job.ID)
	if got := strings.Join(logs, "|"); !strings.Contains(got, "output was lost") || !strings.HasSuffix(got, "seven") {
		t.Fatalf("logs after gap = %q", got)
	}

	// Another device cannot resume this job, and a finished job is not active.
	if _, active, err := store.Resume("device-2", job.ID); err != nil || active {
		t.Fatal("job resumed for the wrong device")
	}
	if err := store.Finish(job.ID, 0, "", false); err != nil {
		t.Fatal(err)
	}
	if _, active, err := store.Resume("device-1", job.ID); err != nil || active {
		t.Fatal("finished job reported as active")
	}
	// Output for a deleted job is discarded rather than stored as an orphan.
	if err := store.Delete(job.ID); err != nil {
		t.Fatal(err)
	}
	add(8, "late\n")
	if logs, _ := store.Logs(job.ID); len(logs) != 0 {
		t.Fatalf("output stored for a deleted job: %v", logs)
	}
}

func TestLogDeltaAndStrictPagination(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)
	job, err := store.CreateRun("device-1", "paginated", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkRunning(job.ID); err != nil {
		t.Fatal(err)
	}

	// Build ~3 KB of lines so minLogPageBytes (1024) spans multiple pages.
	var totalWritten strings.Builder
	for i := 1; i <= 60; i++ {
		line := strings.Repeat("x", 45) + string(rune('A'+(i%26))) + "\n"
		delta, err := store.AppendLogDelta(job.ID, uint64(i), []byte(line), false)
		if err != nil {
			t.Fatal(err)
		}
		if delta == nil || delta.StartOffset != int64(totalWritten.Len()) {
			t.Fatalf("unexpected delta at %d: %+v", i, delta)
		}
		totalWritten.WriteString(line)
		if delta.EndOffset != int64(totalWritten.Len()) {
			t.Fatalf("delta end_offset = %d, want %d", delta.EndOffset, totalWritten.Len())
		}
	}
	full := totalWritten.String()

	// Default tail returns the latest window aligned to a newline.
	tailPage, err := store.LogPage(job.ID, "tail", 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !tailPage.HasMoreBefore || tailPage.HasMoreAfter {
		t.Fatalf("unexpected tail flags: %+v", tailPage)
	}
	if tailPage.EndOffset != int64(len(full)) {
		t.Fatalf("tail end_offset = %d, want %d", tailPage.EndOffset, len(full))
	}
	if tailPage.Text != full[tailPage.StartOffset:tailPage.EndOffset] {
		t.Fatal("tail slice mismatch")
	}

	// Strict before pagination prepends seamlessly without overlap or gap.
	prevPage, err := store.LogPage(job.ID, "before", tailPage.StartOffset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if prevPage.EndOffset != tailPage.StartOffset {
		t.Fatalf("before end_offset = %d, want %d", prevPage.EndOffset, tailPage.StartOffset)
	}
	if prevPage.Text+tailPage.Text != full[prevPage.StartOffset:tailPage.EndOffset] {
		t.Fatal("concatenated before + tail mismatch")
	}

	// Strict after pagination recovers from an earlier offset.
	afterPage, err := store.LogPage(job.ID, "after", prevPage.StartOffset, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if afterPage.StartOffset != prevPage.StartOffset || afterPage.Text != full[afterPage.StartOffset:afterPage.EndOffset] {
		t.Fatalf("after slice mismatch: %+v", afterPage)
	}
}

func newTestStore(t *testing.T, db *database.Database) *Store {
	t.Helper()
	store, err := NewStore(db, filepath.Join(t.TempDir(), "job-logs"))
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func logFileSize(t *testing.T, store *Store, id string) int64 {
	t.Helper()
	info, err := os.Stat(store.logPath(id))
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

// Output is a file per job: deleting, pruning or forgetting the device removes
// it, and bytes left by a write whose row update was lost are overwritten.
func TestJobLogFilesFollowTheJob(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)

	exists := func(id string) bool {
		_, err := os.Stat(store.logPath(id))
		return err == nil
	}
	newJob := func(device string) *Job {
		job, err := store.CreateRun(device, "echo", "", "", "adhoc")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AppendLogDelta(job.ID, 1, []byte("hello\n"), false); err != nil {
			t.Fatal(err)
		}
		if !exists(job.ID) {
			t.Fatalf("no log file for job %s", job.ID)
		}
		return job
	}

	deleted := newJob("dev-a")
	if err := store.Delete(deleted.ID); err != nil {
		t.Fatal(err)
	}
	if exists(deleted.ID) {
		t.Error("Delete left the log file")
	}

	pruned := newJob("dev-a")
	if err := store.Finish(pruned.ID, 0, "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PruneFinished(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if exists(pruned.ID) {
		t.Error("PruneFinished left the log file")
	}

	forgotten := newJob("dev-b")
	if err := store.DeleteDevice("dev-b"); err != nil {
		t.Fatal(err)
	}
	if exists(forgotten.ID) {
		t.Error("DeleteDevice left the log file")
	}

	// Simulate a crash after the file write but before the row update.
	job := newJob("dev-c")
	if err := store.writeLogAt(job.ID, 6, []byte("LOST-WRITE")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AppendLogDelta(job.ID, 2, []byte("world\n"), false); err != nil {
		t.Fatal(err)
	}
	page, err := store.LogPage(job.ID, "tail", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Text != "hello\nworld\n" || page.TotalBytes != 12 {
		t.Errorf("page = %q (%d bytes), want %q", page.Text, page.TotalBytes, "hello\nworld\n")
	}
}

// A service does not hold back an agent upgrade: the reconciler starts it again
// on the new agent. Ad-hoc jobs and tasks would be lost, so they do.
func TestActiveBlockingCountSkipsServices(t *testing.T) {
	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := newTestStore(t, db)

	for _, kind := range []string{"service", "service"} {
		job, err := store.CreateRun("device-1", "sleep 100", "", "script-1", kind)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunning(job.ID); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := store.ActiveBlockingCount("device-1"); err != nil || count != 0 {
		t.Fatalf("ActiveBlockingCount with only services = %d, %v; want 0", count, err)
	}

	for _, kind := range []string{"adhoc", "task"} {
		job, err := store.CreateRun("device-1", "sleep 100", "", "", kind)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.MarkRunning(job.ID); err != nil {
			t.Fatal(err)
		}
	}
	if count, err := store.ActiveBlockingCount("device-1"); err != nil || count != 2 {
		t.Fatalf("ActiveBlockingCount with a job and a task = %d, %v; want 2", count, err)
	}
}
