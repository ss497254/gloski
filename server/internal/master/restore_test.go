package master

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const restoreSnapshot = "2026-01-02-030405"

func writeMarkerDB(t *testing.T, path, value string) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE marker (value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marker (value) VALUES (?)`, value); err != nil {
		t.Fatal(err)
	}
}

func readMarkerDB(t *testing.T, path string) string {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRow(`SELECT value FROM marker`).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func restoreFixture(t *testing.T) (string, string) {
	t.Helper()
	dataDir := t.TempDir()
	backupDir := filepath.Join(dataDir, backupDirName, restoreSnapshot)
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		t.Fatal(err)
	}
	writeMarkerDB(t, filepath.Join(backupDir, "master.db"), "from-backup")
	if err := os.WriteFile(filepath.Join(backupDir, "master-join-token"), []byte("backup-token"), 0600); err != nil {
		t.Fatal(err)
	}
	return dataDir, backupDir
}

func TestVerifyBackup(t *testing.T) {
	dataDir, backupDir := restoreFixture(t)
	if _, err := VerifyBackup(dataDir, restoreSnapshot); err != nil {
		t.Fatalf("valid backup was rejected: %v", err)
	}
	if _, err := VerifyBackup(dataDir, backupDir); err != nil {
		t.Fatalf("explicit backup path was rejected: %v", err)
	}

	if err := os.WriteFile(filepath.Join(backupDir, "master.db"), []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(dataDir, restoreSnapshot); err == nil {
		t.Fatal("corrupt backup was accepted")
	}
	if err := os.Remove(filepath.Join(backupDir, "master-join-token")); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyBackup(dataDir, restoreSnapshot); err == nil {
		t.Fatal("backup without a join token was accepted")
	}
}

func TestRestoreBackupSwapsFilesAndKeepsOldOnes(t *testing.T) {
	dataDir, _ := restoreFixture(t)
	writeMarkerDB(t, filepath.Join(dataDir, "master.db"), "live")
	if err := os.WriteFile(filepath.Join(dataDir, "master-join-token"), []byte("live-token"), 0600); err != nil {
		t.Fatal(err)
	}

	if err := RestoreBackup(dataDir, restoreSnapshot); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	if got := readMarkerDB(t, filepath.Join(dataDir, "master.db")); got != "from-backup" {
		t.Fatalf("restored database has %q, want from-backup", got)
	}
	token, err := os.ReadFile(filepath.Join(dataDir, "master-join-token"))
	if err != nil {
		t.Fatal(err)
	}
	if string(token) != "backup-token" {
		t.Fatalf("restored token = %q, want backup-token", token)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	foundOld := false
	for _, entry := range entries {
		if len(entry.Name()) > len(".pre-restore-") && entry.Name()[:len(".pre-restore-")] == ".pre-restore-" {
			foundOld = true
			if got := readMarkerDB(t, filepath.Join(dataDir, entry.Name(), "master.db")); got != "live" {
				t.Fatalf("previous database has %q, want live", got)
			}
		}
	}
	if !foundOld {
		t.Fatal("previous database was not kept")
	}
}

func TestRestoreBackupMovesStaleWALAside(t *testing.T) {
	dataDir, _ := restoreFixture(t)
	liveDB := filepath.Join(dataDir, "master.db")
	// Keep the connection open: an uncleanly stopped master leaves its WAL
	// behind, and those frames must not be replayed into the restored DB.
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)", liveDB))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE marker (value TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO marker (value) VALUES ('live')`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(liveDB + "-wal"); err != nil {
		t.Fatalf("test did not create a live WAL: %v", err)
	}

	if err := RestoreBackup(dataDir, restoreSnapshot); err != nil {
		t.Fatalf("restore failed: %v", err)
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	foundOldWAL := false
	for _, entry := range entries {
		if len(entry.Name()) > len(".pre-restore-") && entry.Name()[:len(".pre-restore-")] == ".pre-restore-" {
			if _, err := os.Stat(filepath.Join(dataDir, entry.Name(), "master.db-wal")); err == nil {
				foundOldWAL = true
			}
		}
	}
	if !foundOldWAL {
		t.Fatal("stale WAL was not moved aside with the old database")
	}
	db.Close()
	if got := readMarkerDB(t, liveDB); got != "from-backup" {
		t.Fatalf("restored database has %q after a stale WAL, want from-backup", got)
	}
}

func TestRestoreBackupRefusesWhileMasterRuns(t *testing.T) {
	dataDir, _ := restoreFixture(t)
	writeMarkerDB(t, filepath.Join(dataDir, "master.db"), "live")

	lock, err := acquireMasterLock(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.release()

	err = RestoreBackup(dataDir, restoreSnapshot)
	if !errors.Is(err, errMasterRunning) {
		t.Fatalf("restore error = %v, want errMasterRunning", err)
	}
	if got := readMarkerDB(t, filepath.Join(dataDir, "master.db")); got != "live" {
		t.Fatalf("live database changed to %q", got)
	}
}

func TestCleanupRestoreArtifacts(t *testing.T) {
	dataDir, _ := restoreFixture(t)
	writeMarkerDB(t, filepath.Join(dataDir, "master.db"), "live")
	staging := filepath.Join(dataDir, ".restore-1")
	old := filepath.Join(dataDir, ".pre-restore-1")
	if err := os.MkdirAll(staging, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	writeMarkerDB(t, filepath.Join(old, "master.db"), "old")

	cleanupRestoreArtifacts(dataDir)
	for _, dir := range []string{staging, old} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("%s was not cleaned after a good boot", dir)
		}
	}

	// A broken live database must keep the previous one for manual recovery.
	if err := os.MkdirAll(old, 0700); err != nil {
		t.Fatal(err)
	}
	writeMarkerDB(t, filepath.Join(old, "master.db"), "old")
	if err := os.Remove(filepath.Join(dataDir, "master.db")); err != nil {
		t.Fatal(err)
	}
	cleanupRestoreArtifacts(dataDir)
	if _, err := os.Stat(filepath.Join(old, "master.db")); err != nil {
		t.Fatalf("previous database was removed after a failed boot: %v", err)
	}
}
