package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultDataDirIsProjectLocal(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.DataDir != DefaultDataDir {
		t.Fatalf("DefaultConfig().DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if DefaultDataDir != "data" {
		t.Fatalf("DefaultDataDir = %q, want ./data", DefaultDataDir)
	}
}

func TestLoadDiscoversConfigInDataDir(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"port": 9123, "log_level": "debug"}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLOSKI_DATA_DIR", dir)

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9123 || cfg.LogLevel != "debug" {
		t.Fatalf("did not load the discovered config: %+v", cfg)
	}
	if cfg.DataDir != dir {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, dir)
	}
	if cfg.SourceFile() != configPath {
		t.Fatalf("SourceFile() = %q, want %q", cfg.SourceFile(), configPath)
	}
}

func TestLoadResolvesRelativeDataDir(t *testing.T) {
	t.Setenv("GLOSKI_DATA_DIR", "")
	t.Chdir(t.TempDir())

	cfg, err := Load("")
	if err != nil {
		t.Fatal(err)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(wd, "data"); cfg.DataDir != want {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, want)
	}
	if cfg.SourceFile() != "" {
		t.Fatalf("SourceFile() = %q, want empty", cfg.SourceFile())
	}
}
