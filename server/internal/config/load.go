package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func Load(path string) (*Config, error) {
	cfg := DefaultConfig()

	if path == "" {
		path = discoverConfigPath(cfg)
	}

	// An explicitly requested config file must exist and must not carry keys
	// we do not understand; silently using defaults hides operator mistakes.
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read config file %q: %w", path, err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(cfg); err != nil {
			return nil, fmt.Errorf("failed to parse config file %q: %w", path, err)
		}
		if abs, err := filepath.Abs(path); err == nil {
			cfg.sourceFile = abs
		} else {
			cfg.sourceFile = path
		}
		cfg.pins = filePins(cfg, data, cfg.sourceFile)
	}

	// Override with environment variables
	cfg.loadFromEnv()
	cfg.pins = envPins(cfg.pins)

	// Validate configuration
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// discoverConfigPath looks for the conventional config file in the data
// directory, which is where "gloski setup" writes it.
func discoverConfigPath(cfg *Config) string {
	dir := cfg.DataDir
	if env := strings.TrimSpace(os.Getenv("GLOSKI_DATA_DIR")); env != "" {
		dir = env
	}
	candidate := filepath.Join(dir, "config.json")
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}

// SourceFile returns the config file Load read, or "" when it used defaults.
func (c *Config) SourceFile() string {
	return c.sourceFile
}
