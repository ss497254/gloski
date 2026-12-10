package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type startupFile struct {
	DataDir          string        `json:"data_dir"`
	Host             string        `json:"host"`
	Port             int           `json:"port"`
	APIKey           string        `json:"api_key,omitempty"`
	JWTPublicKeyFile string        `json:"jwt_public_key_file,omitempty"`
	Master           startupMaster `json:"master"`
}

type startupMaster struct {
	WebDir        string `json:"web_dir,omitempty"`
	LocalAgent    bool   `json:"local_agent"`
	AgentGRPCPort int    `json:"agent_grpc_port"`
}

// Save writes the startup fields as JSON with owner-only permissions. When the
// file exists, its other fields (allowed_paths, join_token, a pinned setting)
// are kept as they are: Save only replaces the startup fields.
func (c *Config) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	startup, err := json.Marshal(startupFile{
		DataDir:          c.DataDir,
		Host:             c.Host,
		Port:             c.Port,
		APIKey:           c.APIKey,
		JWTPublicKeyFile: c.JWTPublicKeyFile,
		Master: startupMaster{
			WebDir:        c.Master.WebDir,
			LocalAgent:    c.Master.LocalAgent,
			AgentGRPCPort: c.Master.AgentGRPCPort,
		},
	})
	if err != nil {
		return err
	}
	var fields map[string]any
	if err := json.Unmarshal(startup, &fields); err != nil {
		return err
	}

	merged := map[string]any{}
	if existing, err := os.ReadFile(path); err == nil {
		// An unreadable old file is replaced rather than blocking the save.
		_ = json.Unmarshal(existing, &merged)
		if merged == nil {
			merged = map[string]any{}
		}
	}
	for key, value := range fields {
		if key != "master" {
			merged[key] = value
			continue
		}
		master, _ := merged["master"].(map[string]any)
		if master == nil {
			master = map[string]any{}
		}
		for mk, mv := range value.(map[string]any) {
			master[mk] = mv
		}
		merged["master"] = master
	}

	data, err := json.MarshalIndent(merged, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

// IsPathAllowed reports whether path is inside one of AllowedPaths. An empty
