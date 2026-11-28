// Command gloski-agent runs the device-side agent: one gRPC stream to the
// master, executing jobs, file operations and terminal sessions.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/ss497254/gloski/internal/agent"
	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/logger"
)

var (
	version   = "dev"
	buildTime = "unknown"
)

func main() {
	configPath := flag.String("c", "", "Path to config file")
	showVersion := flag.Bool("v", false, "Show version information")
	flag.Parse()

	if *showVersion {
		fmt.Printf("gloski-agent %s (built %s)\n", version, buildTime)
		return
	}

	// This binary is always an agent, regardless of the deployed config file.
	os.Setenv("GLOSKI_MODE", config.ModeAgent)

	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Fatal("Failed to load config: %v", err)
	}
	logger.SetLevel(logger.ParseLevel(cfg.LogLevel))
	if logFile := strings.TrimSpace(os.Getenv("GLOSKI_LOG_FILE")); logFile != "" {
		if err := logger.SetOutputFile(logFile, 1<<20); err != nil {
			logger.Warn("Could not open log file %s: %v", logFile, err)
		}
	}

	logger.Info("Gloski agent %s starting...", version)
	if err := agent.Run(cfg, version); err != nil {
		logger.Fatal("Agent failed: %v", err)
	}
}
