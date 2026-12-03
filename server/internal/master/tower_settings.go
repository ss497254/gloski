package master

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/observability"
)

var (
	errInvalidSetting = errors.New("invalid master setting")
	errSettingPinned  = errors.New("setting is pinned")
)

type towerSettingsPatch struct {
	LogLevel          *string                   `json:"log_level"`
	Observability     *string                   `json:"observability_level"`
	DeviceTimeout     *int                      `json:"device_timeout"`
	DeployTimeout     *int                      `json:"deploy_timeout"`
	AgentGRPCURL      *string                   `json:"agent_grpc_url"`
	AgentGrace        *int                      `json:"agent_grace"`
	SSHKeyFile        *string                   `json:"ssh_key_file"`
	HeartbeatInterval *int                      `json:"heartbeat_interval"`
	AllowedOrigins    *[]string                 `json:"allowed_origins"`
	Probes            *[]config.ProbeDefinition `json:"probes"`
	DirectTransfers   *bool                     `json:"direct_transfers"`
}

// keys lists the settings a patch changes, by their API names.
func (p towerSettingsPatch) keys() []string {
	var keys []string
	add := func(set bool, key string) {
		if set {
			keys = append(keys, key)
		}
	}
	add(p.LogLevel != nil, "log_level")
	add(p.Observability != nil, "observability_level")
	add(p.DeviceTimeout != nil, "device_timeout")
	add(p.DeployTimeout != nil, "deploy_timeout")
	add(p.AgentGRPCURL != nil, "agent_grpc_url")
	add(p.AgentGrace != nil, "agent_grace")
	add(p.SSHKeyFile != nil, "ssh_key_file")
	add(p.HeartbeatInterval != nil, "heartbeat_interval")
	add(p.AllowedOrigins != nil, "allowed_origins")
	add(p.Probes != nil, "probes")
	add(p.DirectTransfers != nil, "direct_transfers")
	return keys
}

func (t *Tower) deployTimeout() time.Duration {
	sec := t.deployTimeoutSec.Load()
	if sec <= 0 {
		return 120 * time.Second
	}
	return time.Duration(sec) * time.Second
}

// towerSettings is the whole runtime setting state. Startup load and PATCH
// both build one of these, validate it and hand it to applySettings, so the
// two paths cannot disagree about validation or side effects.
type towerSettings struct {
	LogLevel      string
	Observability string
	DeviceTimeout int
	DeployTimeout int
	AgentGRPCURL  string
	// AgentGrace is how long, in seconds, an agent may go without the master
	// before it stops everything it started and exits.
	AgentGrace int
	// SSHKeyFile is the private key for deploys; empty uses ssh-agent,
	// ~/.ssh keys and then key-less Tailscale SSH.
	SSHKeyFile string
	// HeartbeatInterval is sent to agents when they register.
	HeartbeatInterval int
	// AllowedOrigins are extra browser origins allowed to write; "*" turns
	// the origin check off.
	AllowedOrigins []string
	// Probes are the native checks run on every device.
	Probes []config.ProbeDefinition
	// DirectTransfers lets a copy between devices go straight from one device
	// to the other; off sends every copy through the master.
	DirectTransfers bool
}

func (t *Tower) currentTowerSettings() towerSettings {
	return towerSettings{
		LogLevel:          logger.LevelString(),
		Observability:     observability.Level(),
		DeviceTimeout:     t.fleetSvc.DeviceTimeout(),
		DeployTimeout:     int(t.deployTimeout() / time.Second),
		AgentGRPCURL:      t.currentAgentGRPCURL(),
		AgentGrace:        t.agentService.MasterGrace(),
		SSHKeyFile:        t.installer.KeyFile(),
		HeartbeatInterval: t.fleetSvc.HeartbeatInterval(),
		AllowedOrigins:    t.allowedOrigins(),
		Probes:            t.currentProbes(),
		DirectTransfers:   !t.directTransfersOff.Load(),
	}
}

// allowedOrigins is read by the origin check on every write request.
func (t *Tower) allowedOrigins() []string {
	if list := t.allowedOriginsList.Load(); list != nil {
		return *list
	}
	return append([]string{}, t.cfg.AllowedOrigins...)
}

func (t *Tower) currentProbes() []config.ProbeDefinition {
	if list := t.probeConfig.Load(); list != nil {
		return *list
	}
	return append([]config.ProbeDefinition{}, t.cfg.Probes...)
}

// pinnedError names what fixes a setting, in the words the dashboard uses.
func (t *Tower) pinnedError(key string) error {
	source := t.cfg.PinnedBy(key)
	if source == "" {
		return nil
	}
	where := "set by " + source
	if !strings.HasPrefix(source, "GLOSKI_") {
		where = "set in " + source
	}
	return fmt.Errorf("%w: %s is %s; change or remove it there to edit it here", errSettingPinned, key, where)
}

// applyStoredSetting overlays one stored row. A bad hand-edited row is ignored
// at startup rather than preventing the master from booting.
func applyStoredSetting(s *towerSettings, key, val string) bool {
	switch key {
	case "log_level":
		lvl := strings.ToLower(strings.TrimSpace(val))
		if !isValidLogLevel(lvl) {
			return false
		}
		s.LogLevel = lvl
	case "observability_level":
		lvl := strings.ToLower(strings.TrimSpace(val))
		if !observability.Valid(lvl) {
			return false
		}
		s.Observability = lvl
	case "device_timeout":
		sec, err := strconv.Atoi(val)
		if err != nil || sec < 5 || sec > 86400 {
			return false
		}
		s.DeviceTimeout = sec
	case "deploy_timeout":
		sec, err := strconv.Atoi(val)
		if err != nil || sec < 10 || sec > 3600 {
			return false
		}
		s.DeployTimeout = sec
	case "agent_grpc_url":
		value := strings.TrimSpace(val)
		if err := validateAgentGRPCURL(value); err != nil {
			return false
		}
		s.AgentGRPCURL = strings.TrimRight(value, "/")
	case "agent_grace":
		sec, err := strconv.Atoi(val)
		if err != nil || !validAgentGrace(sec) {
			return false
		}
		s.AgentGrace = sec
	case "ssh_key_file":
		// Not loaded here: a missing key must not stop the master starting.
		// The self-test reports a key it cannot read.
		s.SSHKeyFile = strings.TrimSpace(val)
	case "heartbeat_interval":
		sec, err := strconv.Atoi(val)
		if err != nil || !validHeartbeat(sec) {
			return false
		}
		s.HeartbeatInterval = sec
	case "allowed_origins":
		var list []string
		if err := json.Unmarshal([]byte(val), &list); err != nil {
			return false
		}
		s.AllowedOrigins = cleanOrigins(list)
	case "probes":
		var list []config.ProbeDefinition
		decoder := json.NewDecoder(bytes.NewReader([]byte(val)))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&list); err != nil {
			return false
		}
		s.Probes = list
	case "direct_transfers":
		on, err := strconv.ParseBool(val)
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
	if check("device_timeout") && (s.DeviceTimeout < 5 || s.DeviceTimeout > 86400) {
		return fmt.Errorf("%w: device_timeout must be between 5 and 86400 seconds", errInvalidSetting)
	}
	if check("deploy_timeout") && (s.DeployTimeout < 10 || s.DeployTimeout > 3600) {
		return fmt.Errorf("%w: deploy_timeout must be between 10 and 3600 seconds", errInvalidSetting)
	}
	if err := validateAgentGRPCURL(s.AgentGRPCURL); check("agent_grpc_url") && err != nil {
		return fmt.Errorf("%w: %v", errInvalidSetting, err)
	}
	if check("agent_grace") && !validAgentGrace(s.AgentGrace) {
		return fmt.Errorf("%w: agent_grace must be between %d and %d seconds", errInvalidSetting, minAgentGrace, maxAgentGrace)
	}
	if check("heartbeat_interval") && !validHeartbeat(s.HeartbeatInterval) {
		return fmt.Errorf("%w: heartbeat_interval must be between %d and %d seconds", errInvalidSetting, minHeartbeat, maxHeartbeat)
	}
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
	for _, item := range s.Probes {
		if _, err := probeDefinition(item); check("probes") && err != nil {
			return fmt.Errorf("%w: probe %s %q: %v", errInvalidSetting, item.Kind, item.Target, err)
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

// applySettings is the single place where settings take effect in the running
// master. It is called only after the values have been written and committed,
// or after a valid startup load.
func (t *Tower) applySettings(s towerSettings) {
	observability.Set(s.Observability)
	// "full" is the broad default: debug on master and agents, every request,
	// spans and header capture. Other levels use the explicit log_level.
	level := s.LogLevel
	if s.Observability == observability.Full {
		level = "debug"
	}
	logger.SetLevel(logger.ParseLevel(level))
	t.fleetSvc.SetDeviceTimeout(s.DeviceTimeout)
	t.deployTimeoutSec.Store(int64(s.DeployTimeout))
	t.agentGRPCURLOverride.Store(strings.TrimRight(strings.TrimSpace(s.AgentGRPCURL), "/"))
	// Pushed to every connected agent at once; later agents get it when they
	// register.
	t.agentService.SetMasterGrace(s.AgentGrace)
	t.installer.SetKeyFile(s.SSHKeyFile)
	// Sent in the registration reply: connected agents keep their interval
	// until they next connect.
	t.fleetSvc.SetHeartbeatInterval(s.HeartbeatInterval)
	t.agentService.SetHeartbeatInterval(s.HeartbeatInterval)
	origins := append([]string{}, s.AllowedOrigins...)
	t.allowedOriginsList.Store(&origins)
	t.directTransfersOff.Store(!s.DirectTransfers)
	t.setProbes(s.Probes)
}

// setProbes replaces the probe runner when the probe list changed, and drops
// stored results of probes that are no longer configured so a device does not
// show stale health forever (a changed target gets a new check ID).
func (t *Tower) setProbes(configured []config.ProbeDefinition) {
	if previous := t.probeConfig.Load(); previous != nil && sameJSON(*previous, configured) {
		return
	}
	list := append([]config.ProbeDefinition{}, configured...)
	t.probeConfig.Store(&list)
	definitions := probeDefinitions(list)
	if len(definitions) == 0 {
		t.probes.Store(nil)
	} else {
		t.probes.Store(newProbeRunner(definitions, t.agentService.Check))
	}
	active := make([]string, 0, len(definitions))
	for _, definition := range definitions {
		active = append(active, definition.ID())
	}
	if removed, err := t.checkStore.PruneUnknownChecks(t.ctx, active, len(definitions) == 0); err != nil {
		logger.Warn("Could not prune results for removed probes: %v", err)
	} else if removed > 0 {
		logger.Info("Removed %d results for probes that are no longer configured", removed)
	}
}

func sameJSON(a, b any) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	return errA == nil && errB == nil && bytes.Equal(left, right)
}

// currentAgentGRPCURL is the override saved from the dashboard, falling back
// to the config file or environment. Empty means "derive it from Tailscale".
func (t *Tower) currentAgentGRPCURL() string {
	if value, ok := t.agentGRPCURLOverride.Load().(string); ok {
		return value
	}
	return strings.TrimRight(strings.TrimSpace(t.cfg.Master.AgentGRPCURL), "/")
}

func (t *Tower) loadTowerSettings() {
	settings := t.currentTowerSettings()
	rows, err := t.db.DB().Query(`SELECT key, value FROM tower_settings`)
	if err != nil {
		logger.Warn("Failed to load tower settings: %v", err)
		return
	}
	defer rows.Close()

	for rows.Next() {
		var key, val string
		if err := rows.Scan(&key, &val); err != nil {
			continue
		}
		if t.cfg.PinnedBy(key) != "" {
			// The file or environment wins over a value saved from the
			// dashboard before the setting was pinned.
			continue
		}
		if !applyStoredSetting(&settings, key, val) {
			logger.Warn("Ignoring invalid tower setting %s=%q", key, val)
		}
	}
	t.applySettings(settings)
}

func isValidLogLevel(lvl string) bool {
	switch lvl {
	case "debug", "info", "warn", "error":
		return true
	default:
		return false
	}
}

func (t *Tower) applyTowerSettings(patch towerSettingsPatch) error {
	changed := map[string]bool{}
	for _, key := range patch.keys() {
		if err := t.pinnedError(key); err != nil {
			return err
		}
		changed[key] = true
	}
	next := t.currentTowerSettings()
	if patch.LogLevel != nil {
		next.LogLevel = strings.ToLower(strings.TrimSpace(*patch.LogLevel))
	}
	if patch.Observability != nil {
		next.Observability = strings.ToLower(strings.TrimSpace(*patch.Observability))
	}
	if patch.DeviceTimeout != nil {
		next.DeviceTimeout = *patch.DeviceTimeout
	}
	if patch.DeployTimeout != nil {
		next.DeployTimeout = *patch.DeployTimeout
	}
	if patch.AgentGRPCURL != nil {
		next.AgentGRPCURL = strings.TrimRight(strings.TrimSpace(*patch.AgentGRPCURL), "/")
	}
	if patch.AgentGrace != nil {
		next.AgentGrace = *patch.AgentGrace
	}
	if patch.SSHKeyFile != nil {
		next.SSHKeyFile = strings.TrimSpace(*patch.SSHKeyFile)
	}
	if patch.HeartbeatInterval != nil {
		next.HeartbeatInterval = *patch.HeartbeatInterval
	}
	if patch.AllowedOrigins != nil {
		next.AllowedOrigins = cleanOrigins(*patch.AllowedOrigins)
	}
	if patch.Probes != nil {
		next.Probes = append([]config.ProbeDefinition{}, *patch.Probes...)
	}
	if patch.DirectTransfers != nil {
		next.DirectTransfers = *patch.DirectTransfers
	}
	if err := validateTowerSettings(next, changed); err != nil {
		return err
	}
	// A key file that cannot be loaded would fail every deploy, including the
	// key-less Tailscale SSH path, so refuse it here with the reason.
	if changed["ssh_key_file"] && next.SSHKeyFile != "" {
		if err := t.installer.CheckKeyFile(next.SSHKeyFile); err != nil {
			return fmt.Errorf("%w: ssh_key_file %s cannot be used: %v", errInvalidSetting, next.SSHKeyFile, err)
		}
	}

	tx, err := t.db.DB().Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	upsert := func(key, value string) error {
		_, err := tx.Exec(`
			INSERT INTO tower_settings (key, value, updated_at) VALUES (?, ?, CURRENT_TIMESTAMP)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at
		`, key, value)
		return err
	}

	origins, err := json.Marshal(next.AllowedOrigins)
	if err != nil {
		return err
	}
	probes, err := json.Marshal(next.Probes)
	if err != nil {
		return err
	}
	for key, value := range map[string]string{
		"log_level":           next.LogLevel,
		"observability_level": next.Observability,
		"device_timeout":      strconv.Itoa(next.DeviceTimeout),
		"deploy_timeout":      strconv.Itoa(next.DeployTimeout),
		"agent_grpc_url":      next.AgentGRPCURL,
		"agent_grace":         strconv.Itoa(next.AgentGrace),
		"ssh_key_file":        next.SSHKeyFile,
		"heartbeat_interval":  strconv.Itoa(next.HeartbeatInterval),
		"allowed_origins":     string(origins),
		"probes":              string(probes),
		"direct_transfers":    strconv.FormatBool(next.DirectTransfers),
	} {
		// A pinned value lives in the file or environment, not here.
		if t.cfg.PinnedBy(key) != "" {
			continue
		}
		if err := upsert(key, value); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	t.applySettings(next)
	return nil
}

func (t *Tower) runMaintenanceNow() (time.Time, error) {
	t.pruneJobs()
	return t.maintenanceState()
}

func (t *Tower) towerInfoPayload() map[string]interface{} {
	list, err := t.fleetSvc.List()
	online := 0
	total := 0
	if err == nil {
		total = len(list)
		for i := range list {
			if list[i].Status == fleet.StatusOnline {
				online++
			}
		}
	}

	lastAt, lastErr := t.maintenanceState()
	agentURL, agentURLErr := t.agentGRPCURL()
	payload := map[string]interface{}{
		"mode":                "master",
		"name":                t.name,
		"version":             t.version,
		"started_at":          t.startedAt,
		"devices":             total,
		"online":              online,
		"heartbeat_interval":  t.fleetSvc.HeartbeatInterval(),
		"device_timeout":      t.fleetSvc.DeviceTimeout(),
		"deploy_timeout":      int(t.deployTimeoutSec.Load()),
		"agent_grace":         t.agentService.MasterGrace(),
		"log_level":           logger.LevelString(),
		"observability_level": observability.Level(),
		"port":                t.cfg.Port,
		"listen_addr":         t.cfg.Addr(),
		"data_dir":            t.cfg.DataDir,
		"config_file":         t.cfg.SourceFile(),
		"local_agent":         t.cfg.Master.LocalAgent,
		"agent_grpc_port":     t.cfg.Master.AgentGRPCPort,
		"agent_grpc_url":      t.currentAgentGRPCURL(),
		"deploy_available":    t.installer.Available(),
		"agent_builds":        t.dist.Builds(),
		"tailscale_available": t.tailnetClient.Available(),
		"tailscale_socket":    t.tailnetClient.Socket(),
		"web_source":          t.webSource(),
		"ssh_key_file":        t.installer.KeyFile(),
		"allowed_origins":     t.allowedOrigins(),
		"probes":              t.currentProbes(),
		"direct_transfers":    !t.directTransfersOff.Load(),
		// pinned maps each setting fixed by the config file or environment
		// to what fixes it: a GLOSKI_ variable name or the config file path.
		"pinned": t.cfg.Pinned(),
	}
	if agentURLErr == nil {
		payload["agent_grpc_url_effective"] = agentURL
	} else {
		payload["agent_grpc_url_error"] = agentURLErr.Error()
	}
	if !lastAt.IsZero() {
		payload["last_maintenance_at"] = lastAt
	}
	if lastErr != nil {
		payload["last_maintenance_error"] = lastErr.Error()
	}
	return payload
}
