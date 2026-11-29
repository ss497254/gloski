// Command gloski runs the master: the dashboard, browser API, SQLite state and
// agent lifecycle. The device-side binary is gloski-agent.
package main

import (
	"flag"
	"os"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master"
)

var (
	version   = "dev"
	buildTime = "unknown"
)

func main() {
	configPath := flag.String("c", "", "Path to config file")
	mode := flag.String("mode", "", "Operating mode (master by default)")
	showVersion := flag.Bool("v", false, "Show version information")
	restore := flag.String("restore", "", "Restore a backup snapshot with the master stopped")
	flag.Parse()

	if *showVersion {
		logger.Info("Gloski %s (built %s)", version, buildTime)
		os.Exit(0)
	}

	if *mode != "" {
		os.Setenv("GLOSKI_MODE", *mode)
	}

	cfg, err := config.Load(*configPath)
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
