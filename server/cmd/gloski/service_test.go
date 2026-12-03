package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSystemdUserUnit(t *testing.T) {
	unit := systemdUserUnit("/opt/gloski/gloski", "/home/me/gloski/data/config.json", "/home/me/gloski")

	for _, want := range []string{
		"[Unit]",
		"WorkingDirectory=/home/me/gloski",
		"ExecStart=/opt/gloski/gloski -c /home/me/gloski/data/config.json",
		"Restart=always",
		"WantedBy=default.target",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit does not contain %q:\n%s", want, unit)
		}
	}
}

func TestServiceInstallWritesConfigWhenMissing(t *testing.T) {
	tmp := t.TempDir()
	oldConfigHome := os.Getenv("XDG_CONFIG_HOME")
	if err := os.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config")); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Setenv("XDG_CONFIG_HOME", oldConfigHome) }()

	dataDir := filepath.Join(tmp, "data")
	if err := runServiceInstall([]string{"-data", dataDir}); err != nil {
		t.Fatalf("runServiceInstall() error = %v", err)
	}
	configPath := filepath.Join(dataDir, "config.json")
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("config was not written: %v", err)
	}
	unitPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "systemd", "user", serviceUnitName)
	unit, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "-c "+configPath) {
		t.Fatalf("unit does not point at the written config:\n%s", unit)
	}
}

func TestSystemdArgQuotesSpaces(t *testing.T) {
	if got := systemdArg("/home/me/my tower/gloski"); got != `"/home/me/my tower/gloski"` {
		t.Fatalf("systemdArg = %q", got)
	}
	if got := systemdArg("/opt/gloski"); got != "/opt/gloski" {
		t.Fatalf("systemdArg = %q", got)
	}
}
