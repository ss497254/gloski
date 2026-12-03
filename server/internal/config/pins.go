package config

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
)

// A web setting is one the dashboard can change at runtime (it is saved in
// the master's tower_settings table). The same value may also come from the
// config file or an environment variable; when it does, that source pins it:
// the dashboard shows it read-only and a change through the API is refused.
type webSetting struct {
	key  string   // the name used by the API and tower_settings
	env  string   // the environment variable that sets it
	path []string // where it sits in the config file
	get  func(*Config) any
}

var webSettings = []webSetting{
	{"log_level", "GLOSKI_LOG_LEVEL", []string{"log_level"}, func(c *Config) any { return c.LogLevel }},
	{"observability_level", "GLOSKI_OBSERVABILITY", []string{"observability_level"}, func(c *Config) any { return c.ObservabilityLevel }},
	{"allowed_origins", "GLOSKI_ALLOWED_ORIGINS", []string{"allowed_origins"}, func(c *Config) any { return c.AllowedOrigins }},
	{"probes", "GLOSKI_PROBES", []string{"probes"}, func(c *Config) any { return c.Probes }},
	{"device_timeout", "GLOSKI_MASTER_DEVICE_TIMEOUT", []string{"master", "device_timeout"}, func(c *Config) any { return c.Master.DeviceTimeout }},
	{"heartbeat_interval", "GLOSKI_MASTER_HEARTBEAT_INTERVAL", []string{"master", "heartbeat_interval"}, func(c *Config) any { return c.Master.HeartbeatInterval }},
	{"deploy_timeout", "GLOSKI_MASTER_DEPLOY_TIMEOUT", []string{"master", "deploy_timeout"}, func(c *Config) any { return c.Master.DeployTimeout }},
	{"agent_grace", "GLOSKI_MASTER_AGENT_GRACE", []string{"master", "agent_grace"}, func(c *Config) any { return c.Master.AgentGrace }},
	{"agent_grpc_url", "GLOSKI_MASTER_AGENT_GRPC_URL", []string{"master", "agent_grpc_url"}, func(c *Config) any { return c.Master.AgentGRPCURL }},
	{"ssh_key_file", "GLOSKI_MASTER_SSH_KEY_FILE", []string{"master", "ssh_key_file"}, func(c *Config) any { return c.Master.SSHKeyFile }},
}

// Pinned returns the web settings fixed by the config file or the
// environment, mapped to what fixes them: the environment variable name
// (GLOSKI_...) or the config file path. Settings absent from the map are
// edited from the dashboard.
func (c *Config) Pinned() map[string]string {
	pins := make(map[string]string, len(c.pins))
	for key, source := range c.pins {
		pins[key] = source
	}
	return pins
}

// PinnedBy returns what pins one web setting, or "".
func (c *Config) PinnedBy(key string) string {
	return c.pins[key]
}

// filePins finds the web settings the config file sets. A key written with
// the built-in default value does not pin: older "gloski setup" runs wrote
// every field at its default, and those files must not lock the dashboard.
func filePins(c *Config, data []byte, source string) map[string]string {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	var master map[string]json.RawMessage
	if value, ok := raw["master"]; ok {
		_ = json.Unmarshal(value, &master)
	}
	defaults := DefaultConfig()
	pins := map[string]string{}
	for _, setting := range webSettings {
		section := raw
		if len(setting.path) == 2 {
			section = master
		}
		if _, ok := section[setting.path[len(setting.path)-1]]; !ok {
			continue
		}
		if sameValue(setting.get(c), setting.get(defaults)) {
			continue
		}
		pins[setting.key] = source
	}
	return pins
}

// envPins finds the web settings set by a non-empty environment variable.
func envPins(pins map[string]string) map[string]string {
	if pins == nil {
		pins = map[string]string{}
	}
	for _, setting := range webSettings {
		if strings.TrimSpace(os.Getenv(setting.env)) != "" {
			pins[setting.key] = setting.env
		}
	}
	return pins
}

// sameValue compares two setting values as JSON, so an empty list and a
// missing (null) list count as the same.
func sameValue(a, b any) bool {
	encode := func(value any) []byte {
		data, err := json.Marshal(value)
		if err != nil || bytes.Equal(data, []byte("null")) {
			return []byte("[]")
		}
		return data
	}
	return bytes.Equal(encode(a), encode(b))
}
