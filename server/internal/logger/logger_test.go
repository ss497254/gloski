package logger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingFileCapsSizeAndKeepsSingleBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agent.log")

	rf, err := NewRotatingFile(path, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer rf.Close()

	chunk := strings.Repeat("a", 60) + "\n"
	for i := 0; i < 6; i++ {
		if _, err := rf.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() > 100 {
		t.Fatalf("active log size = %d, want <= 100", info.Size())
	}
	backupInfo, err := os.Stat(path + ".1")
	if err != nil {
		t.Fatalf("expected backup log %s.1: %v", path, err)
	}
	if backupInfo.Size() > 100 {
		t.Fatalf("backup log size = %d, want <= 100", backupInfo.Size())
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected exactly 2 log files, got %d", len(entries))
	}
}
