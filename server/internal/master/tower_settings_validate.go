package master

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/observability"
)

// Bounds are shared by startup loading and PATCH validation. A hand-edited row
// with an out-of-range value is ignored at startup, so the two paths must
// agree on what a valid value is.
const (
	minDeviceTimeout = 5
	maxDeviceTimeout = 86400
	minDeployTimeout = 10
	maxDeployTimeout = 3600
)

// applyStoredSetting overlays one stored row. A bad hand-edited row is ignored
// at startup rather than preventing the master from booting.
func applyStoredSetting(s *towerSettings, key, rawValue string) bool {
	switch key {
	case "log_level":
		lvl := strings.ToLower(strings.TrimSpace(rawValue))
		if !isValidLogLevel(lvl) {
			return false
		}
		s.LogLevel = lvl
	case "observability_level":
		lvl := strings.ToLower(strings.TrimSpace(rawValue))
		if !observability.Valid(lvl) {
			return false
		}
		s.Observability = lvl
	case "device_timeout":
		sec, ok := parseBounded(rawValue, minDeviceTimeout, maxDeviceTimeout)
		if !ok {
			return false
		}
		s.DeviceTimeout = sec
	case "deploy_timeout":
		sec, ok := parseBounded(rawValue, minDeployTimeout, maxDeployTimeout)
		if !ok {
			return false
		}
		s.DeployTimeout = sec
	case "agent_grpc_url":
		value := strings.TrimSpace(rawValue)
		if err := validateAgentGRPCURL(value); err != nil {
			return false
		}
		s.AgentGRPCURL = strings.TrimRight(value, "/")
	case "agent_grace":
		sec, ok := parseBounded(rawValue, minAgentGrace, maxAgentGrace)
		if !ok {
			return false
		}
		s.AgentGrace = sec
	case "ssh_key_file":
		// Not loaded here: a missing key must not stop the master starting.
		// The self-test reports a key it cannot read.
		s.SSHKeyFile = strings.TrimSpace(rawValue)
	case "heartbeat_interval":
		sec, ok := parseBounded(rawValue, minHeartbeat, maxHeartbeat)
		if !ok {
			return false
		}
		s.HeartbeatInterval = sec
	case "allowed_origins":
		var list []string
		if err := json.Unmarshal([]byte(rawValue), &list); err != nil {
			return false
		}
		s.AllowedOrigins = cleanOrigins(list)
	case "probes":
		var list []config.ProbeDefinition
		decoder := json.NewDecoder(bytes.NewReader([]byte(rawValue)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&list); err != nil {
			return false
		}
		s.Probes = list
	case "direct_transfers":
		on, err := strconv.ParseBool(rawValue)
		if err != nil {
			return false
		}
		s.DirectTransfers = on
	default:
		return false
	}
	return true
}

const (
	minHeartbeat = 2
	maxHeartbeat = 300
)

// parseBounded parses an integer setting and checks it against its bounds,
// the shape every numeric setting in applyStoredSetting shares.
func parseBounded(raw string, min, max int) (int, bool) {
	sec, err := strconv.Atoi(raw)
	if err != nil || sec < min || sec > max {
		return 0, false
	}
	return sec, true
}

func validHeartbeat(sec int) bool {
	return sec >= minHeartbeat && sec <= maxHeartbeat
}

// cleanOrigins trims entries and drops empty ones and trailing slashes.
func cleanOrigins(list []string) []string {
	cleaned := []string{}
	for _, entry := range list {
		if entry = strings.TrimRight(strings.TrimSpace(entry), "/"); entry != "" {
			cleaned = append(cleaned, entry)
		}
	}
	return cleaned
}

// validateTowerSettings checks the settings a PATCH changes. Values it does
// not change are left alone, so a value pinned by the environment that this
// master merely tolerates cannot block every other change.
func validateTowerSettings(s towerSettings, changed map[string]bool) error {
	check := func(keys ...string) bool {
		for _, key := range keys {
			if changed[key] {
				return true
			}
		}
		return false
	}
	if check("log_level") && !isValidLogLevel(s.LogLevel) {
		return fmt.Errorf("%w: log_level must be debug, info, warn, or error", errInvalidSetting)
	}
	if check("observability_level") && !observability.Valid(s.Observability) {
		return fmt.Errorf("%w: observability_level must be full, normal, or lean", errInvalidSetting)
	}
	if check("device_timeout") && (s.DeviceTimeout < minDeviceTimeout || s.DeviceTimeout > maxDeviceTimeout) {
		return fmt.Errorf("%w: device_timeout must be between %d and %d seconds", errInvalidSetting, minDeviceTimeout, maxDeviceTimeout)
	}
	if check("deploy_timeout") && (s.DeployTimeout < minDeployTimeout || s.DeployTimeout > maxDeployTimeout) {
		return fmt.Errorf("%w: deploy_timeout must be between %d and %d seconds", errInvalidSetting, minDeployTimeout, maxDeployTimeout)
	}
	// Only values in the patch are validated: an unchanged value may be
	// pinned by the config file or environment and merely tolerated here.
	if check("agent_grpc_url") {
		if err := validateAgentGRPCURL(s.AgentGRPCURL); err != nil {
			return fmt.Errorf("%w: %v", errInvalidSetting, err)
		}
	}
	if check("agent_grace") && !validAgentGrace(s.AgentGrace) {
		return fmt.Errorf("%w: agent_grace must be between %d and %d seconds", errInvalidSetting, minAgentGrace, maxAgentGrace)
	}
	if check("heartbeat_interval") && !validHeartbeat(s.HeartbeatInterval) {
		return fmt.Errorf("%w: heartbeat_interval must be between %d and %d seconds", errInvalidSetting, minHeartbeat, maxHeartbeat)
	}
	// A heartbeat at or beyond the offline timeout would mark every device
	// offline between heartbeats, so these two settings must move together.
	if check("heartbeat_interval", "device_timeout") && s.HeartbeatInterval >= s.DeviceTimeout {
		return fmt.Errorf("%w: heartbeat_interval (%d s) must be shorter than device_timeout (%d s), or every device would flap offline", errInvalidSetting, s.HeartbeatInterval, s.DeviceTimeout)
	}
	for _, entry := range s.AllowedOrigins {
		if !check("allowed_origins") || entry == "*" {
			continue
		}
		if parsed, err := url.Parse(entry); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("%w: allowed origin %q must be * or an origin such as https://gloski.example.com", errInvalidSetting, entry)
		}
	}
	if check("probes") {
		for _, item := range s.Probes {
			if _, err := probeDefinition(item); err != nil {
				return fmt.Errorf("%w: probe %s %q: %v", errInvalidSetting, item.Kind, item.Target, err)
			}
		}
	}
	return nil
}

// The grace period must outlast an ordinary master restart: agents retry at
// most every 30 s, so anything under a minute would kill them during one.
const (
	minAgentGrace = 60
	maxAgentGrace = 86400
)

func validAgentGrace(sec int) bool {
	return sec >= minAgentGrace && sec <= maxAgentGrace
}

func validateAgentGRPCURL(value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return errors.New("agent_grpc_url must be an http(s) URL such as http://10.0.0.4:9090")
	}
	return nil
}

// isValidLogLevel reports whether lvl is one of the levels the logger accepts.
func isValidLogLevel(lvl string) bool {
	switch lvl {
	case "debug", "info", "warn", "error":
		return true
	default:
		return false
	}
}
