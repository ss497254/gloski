package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRejectsMissingExplicitConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted an explicit path that does not exist")
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"port": 9000, "typo_field": true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load accepted an unknown config key")
	}
}

func TestLoadAcceptsValidExplicitConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"port": 9000, "log_level": "debug"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9000 || cfg.LogLevel != "debug" {
		t.Fatalf("loaded config = %+v", cfg)
	}
}

func TestLoadPinsSettingsFromFileAndEnv(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	// device_timeout differs from the default and pins; heartbeat_interval is
	// written at its default (as old "gloski setup" files do) and does not.
	body := `{"port": 9000, "log_level": "info", "master": {"device_timeout": 90, "heartbeat_interval": 10}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLOSKI_MASTER_SSH_KEY_FILE", "/tmp/key")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	pins := cfg.Pinned()
	if pins["device_timeout"] != cfg.SourceFile() {
		t.Fatalf("device_timeout pin = %q, want the config file", pins["device_timeout"])
	}
	if pins["ssh_key_file"] != "GLOSKI_MASTER_SSH_KEY_FILE" {
		t.Fatalf("ssh_key_file pin = %q", pins["ssh_key_file"])
	}
	for _, key := range []string{"heartbeat_interval", "log_level", "probes"} {
		if pins[key] != "" {
			t.Fatalf("%s pinned by %q, want unpinned", key, pins[key])
		}
	}
}

func TestSaveWritesOnlyStartupFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := DefaultConfig()
	cfg.Port = 9001
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Port != 9001 || len(loaded.Pinned()) != 0 {
		t.Fatalf("port = %d, pins = %v; a saved file must pin nothing", loaded.Port, loaded.Pinned())
	}
	data, _ := os.ReadFile(path)
	for _, field := range []string{"log_level", "heartbeat_interval", "probes", "allowed_origins"} {
		if strings.Contains(string(data), field) {
			t.Fatalf("saved file contains %q:\n%s", field, data)
		}
	}
}

func TestSaveKeepsOtherFieldsOfAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	old := `{"port": 8080, "allowed_paths": ["/srv"], "master": {"join_token": "keep-me", "heartbeat_interval": 20}}`
	if err := os.WriteFile(path, []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Port = 9001
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Port != 9001 {
		t.Fatalf("port = %d, want 9001", loaded.Port)
	}
	if len(loaded.AllowedPaths) != 1 || loaded.Master.JoinToken != "keep-me" || loaded.Master.HeartbeatInterval != 20 {
		t.Fatalf("existing fields lost: paths=%v token=%q heartbeat=%d", loaded.AllowedPaths, loaded.Master.JoinToken, loaded.Master.HeartbeatInterval)
	}
}
