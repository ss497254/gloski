package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (c *Config) Validate() error {
	return c.validate()
}

func (c *Config) validate() error {
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = DefaultDataDir
	}
	// Resolve once so the database, logs and lock all point at the same place
	// no matter which directory a later process is started from.
	if abs, err := filepath.Abs(c.DataDir); err == nil {
		c.DataDir = abs
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid port: %d", c.Port)
	}

	switch c.Mode {
	case ModeMaster:
		// Master user auth is optional. Agent endpoints use per-device tokens.
		if c.Master.DeviceTimeout <= 0 {
			c.Master.DeviceTimeout = 45
		}
		if c.Master.HeartbeatInterval <= 0 {
			c.Master.HeartbeatInterval = 10
		}
		if c.Master.DeployTimeout <= 0 {
			c.Master.DeployTimeout = 120
		}
		if c.Master.AgentGrace <= 0 {
			c.Master.AgentGrace = 300
		}
	case ModeAgent:
		// The device token is assigned during enrollment, so API auth is not
		// required in the local config.
		if c.Agent.HeartbeatInterval <= 0 {
			c.Agent.HeartbeatInterval = 10
		}
	default:
		return fmt.Errorf("invalid mode %q (expected master or agent)", c.Mode)
	}

	// Load JWT public key from file if specified
	if c.JWTPublicKeyFile != "" && c.JWTPublicKey == "" {
		data, err := os.ReadFile(c.JWTPublicKeyFile)
		if err != nil {
			return fmt.Errorf("failed to read JWT public key file: %w", err)
		}
		c.JWTPublicKey = string(data)
	}

	return nil
}

// Addr returns the host:port the dashboard listens on.
func (c *Config) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

// startupFile is what Save writes: only what the master needs before the
// dashboard is up. Everything else is set from the Settings page; a value
