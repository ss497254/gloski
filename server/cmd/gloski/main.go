// Command gloski runs the master: the dashboard, browser API, SQLite state and
// agent lifecycle. The device-side binary is gloski-agent.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master"
)

var (
	version   = "dev"
	buildTime = "unknown"
)

func main() {
	// The master is a long-lived process with a modest live heap (fleet
	// state, in-memory metrics, log queue); the default GC target of 100%
	// lets the heap double before collecting. 50% trades a little CPU for
	// a noticeably smaller peak RSS, and an explicit GOGC still wins.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}

	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "setup":
			if err := runSetup(args[1:]); err != nil {
				logger.Fatal("setup failed: %v", err)
			}
			return
		case "service":
			if err := runService(args[1:]); err != nil {
				logger.Fatal("service failed: %v", err)
			}
			return
		case "help", "-h", "--help":
			printUsage(os.Stdout)
			return
		}
	}

	flags := flag.NewFlagSet("gloski", flag.ExitOnError)
	configPath := flags.String("c", "", "Path to config file (default: <data_dir>/config.json)")
	showVersion := flags.Bool("v", false, "Show version information")
	restore := flags.String("restore", "", "Restore a backup snapshot with the master stopped")
	dataDir := flags.String("data", "", "Data directory (default: ./data)")
	host := flags.String("host", "", "Dashboard listen host (default: 127.0.0.1)")
	port := flags.Int("port", 0, "Dashboard listen port (default: 8080)")
	_ = flags.Parse(args)

	if *showVersion {
		logger.Info("Gloski %s (built %s)", version, buildTime)
		os.Exit(0)
	}

	cfg, err := loadConfig(*configPath, *dataDir, *host, *port)
	if err != nil {
		logger.Debug("Failed to load config.")
		logger.Fatal("%v", err)
	}
	logger.SetLevel(logger.ParseLevel(cfg.LogLevel))

	if *restore != "" {
		if err := master.RestoreBackup(cfg.DataDir, *restore); err != nil {
			logger.Fatal("Restore failed: %v", err)
		}
		logger.Info("Restored backup %s", *restore)
		return
	}

	switch cfg.Mode {
	case config.ModeMaster:
		logger.Info("Gloski master %s starting...", version)
		if err := master.Run(cfg, version); err != nil {
			logger.Fatal("Master failed: %v", err)
		}
	case config.ModeAgent:
		logger.Fatal("gloski no longer runs in agent mode; use the gloski-agent binary")
	default:
		logger.Fatal("Unknown mode %q", cfg.Mode)
	}
}

// loadConfig applies the command-line overrides on top of defaults, the config
// file and the environment. An explicit -data also selects that directory's
// config.json, which is where "gloski setup" writes it.
func loadConfig(configPath, dataDir, host string, port int) (*config.Config, error) {
	path := configPath
	if path == "" && dataDir != "" {
		candidate := filepath.Join(dataDir, "config.json")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			path = candidate
		}
	}

	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	if dataDir != "" {
		abs, err := filepath.Abs(dataDir)
		if err != nil {
			return nil, fmt.Errorf("invalid data directory %q: %w", dataDir, err)
		}
		cfg.DataDir = abs
	}
	if host != "" {
		cfg.Host = host
	}
	if port != 0 {
		cfg.Port = port
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `Gloski control tower %s

Usage:
  gloski [flags]                 Run the master (default: 127.0.0.1:8080, ./data)
  gloski setup [flags]           Write a config file interactively
  gloski service install [flags] Install a systemd user service
  gloski service uninstall       Remove the systemd user service
  gloski -restore <snapshot>     Restore a backup with the master stopped

Run flags:
  -c <file>      Config file (default: <data_dir>/config.json)
  -data <dir>    Data directory (default: ./data)
  -host <addr>   Dashboard listen host (default: 127.0.0.1)
  -port <port>   Dashboard listen port (default: 8080)
  -v             Show version

Examples:
  ./gloski                       Just run it; state goes to ./data
  ./gloski -port 1234            Same, on another port
  ./gloski setup                 Pick a data directory, address and port
  ./gloski service install -now  Start it at login with systemd
`, version)
}
