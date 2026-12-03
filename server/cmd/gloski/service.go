package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/ss497254/gloski/internal/logger"
)

const serviceUnitName = "gloski.service"

func runService(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: gloski service install [flags] | gloski service uninstall")
	}
	switch args[0] {
	case "install":
		return runServiceInstall(args[1:])
	case "uninstall":
		return runServiceUninstall(args[1:])
	case "help", "-h", "--help":
		fmt.Fprintln(os.Stdout, "usage: gloski service install [-now] [-c file] [-data dir] [-host addr] [-port port]")
		fmt.Fprintln(os.Stdout, "       gloski service uninstall")
		return nil
	default:
		return fmt.Errorf("unknown service command %q (expected install or uninstall)", args[0])
	}
}

type serviceInstallOptions struct {
	ConfigPath string
	DataDir    string
	Host       string
	Port       int
	Now        bool
}

func runServiceInstall(args []string) error {
	if runtime.GOOS != "linux" {
		return errors.New("systemd services are only installed on Linux; run the binary directly on this system")
	}

	opts := serviceInstallOptions{}
	flags := flag.NewFlagSet("service install", flag.ExitOnError)
	flags.StringVar(&opts.ConfigPath, "c", "", "Config file (default: <data_dir>/config.json)")
	flags.StringVar(&opts.DataDir, "data", "", "Data directory")
	flags.StringVar(&opts.Host, "host", "", "Dashboard listen host")
	flags.IntVar(&opts.Port, "port", 0, "Dashboard listen port")
	flags.BoolVar(&opts.Now, "now", false, "Enable and start the service now")
	_ = flags.Parse(args)

	cfg, err := loadConfig(opts.ConfigPath, opts.DataDir, opts.Host, opts.Port)
	if err != nil {
		return err
	}

	// Persist the effective settings so the unit does not depend on the
	// directory systemd starts in, nor on overrides passed only to this
	// install command.
	overrides := opts.DataDir != "" || opts.Host != "" || opts.Port != 0
	configPath := opts.ConfigPath
	if configPath == "" {
		configPath = cfg.SourceFile()
	}
	if configPath == "" {
		configPath = filepath.Join(cfg.DataDir, "config.json")
	}
	// Always persist effective settings: a unit with `-c <path>` must not point
	// at a file that was never created.
	if cfg.SourceFile() == "" || overrides || opts.ConfigPath != "" {
		if err := cfg.Save(configPath); err != nil {
			return fmt.Errorf("write config file: %w", err)
		}
		logger.Info("Wrote config file %s", configPath)
	}

	binary, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the gloski binary: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		binary = resolved
	}
	workDir, err := os.Getwd()
	if err != nil {
		workDir = ""
	}

	unitPath, err := userUnitPath()
	if err != nil {
		return err
	}
	unit := systemdUserUnit(binary, configPath, workDir)
	if err := os.MkdirAll(filepath.Dir(unitPath), 0755); err != nil {
		return err
	}
	if err := os.WriteFile(unitPath, []byte(unit), 0644); err != nil {
		return err
	}
	logger.Info("Wrote %s", unitPath)

	if err := runSystemctl("daemon-reload"); err != nil {
		return err
	}
	if opts.Now {
		if err := runSystemctl("enable", "--now", serviceUnitName); err != nil {
			return err
		}
		logger.Info("Service enabled and started")
	} else {
		logger.Info("Enable it with: systemctl --user enable --now %s", serviceUnitName)
	}
	return nil
}

func runServiceUninstall(args []string) error {
	flags := flag.NewFlagSet("service uninstall", flag.ExitOnError)
	_ = flags.Parse(args)
	if runtime.GOOS != "linux" {
		return errors.New("systemd services are only installed on Linux")
	}

	unitPath, err := userUnitPath()
	if err != nil {
		return err
	}

	// Stop a running unit first. A unit that was never enabled makes this
	// fail, which is fine: the goal is that it is gone afterwards.
	_ = runSystemctl("disable", "--now", serviceUnitName)
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = runSystemctl("daemon-reload")
	logger.Info("Removed %s", unitPath)
	return nil
}

// systemdUserUnit renders the unit written by "service install". Kept as a
// small pure function so the exact ExecStart line is testable.
func systemdUserUnit(binary, configPath, workDir string) string {
	var b strings.Builder
	b.WriteString("[Unit]\n")
	b.WriteString("Description=Gloski control tower\n")
	b.WriteString("After=network-online.target\n")
	b.WriteString("Wants=network-online.target\n\n")
	b.WriteString("[Service]\n")
	b.WriteString("Type=simple\n")
	if workDir != "" {
		b.WriteString("WorkingDirectory=")
		b.WriteString(systemdArg(workDir))
		b.WriteString("\n")
	}
	b.WriteString("ExecStart=")
	b.WriteString(systemdArg(binary))
	b.WriteString(" -c ")
	b.WriteString(systemdArg(configPath))
	b.WriteString("\n")
	b.WriteString("Restart=always\n")
	b.WriteString("RestartSec=5\n\n")
	b.WriteString("[Install]\n")
	b.WriteString("WantedBy=default.target\n")
	return b.String()
}

// systemdArg quotes a value only when it would otherwise be split. systemd
// understands the C-style escapes strconv.Quote produces.
func systemdArg(value string) string {
	if value == "" {
		return `""`
	}
	if !strings.ContainsAny(value, " \t\n\"'\\") {
		return value
	}
	return strconv.Quote(value)
}

func userUnitPath() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the home directory: %w", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "systemd", "user", serviceUnitName), nil
}

func runSystemctl(args ...string) error {
	command := exec.Command("systemctl", append([]string{"--user"}, args...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(output))
		if message == "" {
			return fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
		}
		return fmt.Errorf("systemctl --user %s: %w: %s", strings.Join(args, " "), err, message)
	}
	return nil
}
