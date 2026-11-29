package master

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
)

var errInvalidSetting = errors.New("invalid master setting")

type towerSettingsPatch struct {
	LogLevel      *string `json:"log_level"`
	DeviceTimeout *int    `json:"device_timeout"`
	DeployTimeout *int    `json:"deploy_timeout"`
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
	DeviceTimeout int
	DeployTimeout int
}

func (t *Tower) currentTowerSettings() towerSettings {
	return towerSettings{
		LogLevel:      logger.LevelString(),
		DeviceTimeout: t.fleetSvc.DeviceTimeout(),
		DeployTimeout: int(t.deployTimeout() / time.Second),
	}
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
	default:
		return false
	}
	return true
}

func validateTowerSettings(s towerSettings) error {
	if !isValidLogLevel(s.LogLevel) {
		return fmt.Errorf("%w: log_level must be debug, info, warn, or error", errInvalidSetting)
	}
	if s.DeviceTimeout < 5 || s.DeviceTimeout > 86400 {
		return fmt.Errorf("%w: device_timeout must be between 5 and 86400 seconds", errInvalidSetting)
	}
	if s.DeployTimeout < 10 || s.DeployTimeout > 3600 {
		return fmt.Errorf("%w: deploy_timeout must be between 10 and 3600 seconds", errInvalidSetting)
	}
	return nil
}

// applySettings is the single place where settings take effect in the running
// master. It is called only after the values have been written and committed,
// or after a valid startup load.
func (t *Tower) applySettings(s towerSettings) {
	logger.SetLevel(logger.ParseLevel(s.LogLevel))
	t.fleetSvc.SetDeviceTimeout(s.DeviceTimeout)
	t.deployTimeoutSec.Store(int64(s.DeployTimeout))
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
	next := t.currentTowerSettings()
	if patch.LogLevel != nil {
		next.LogLevel = strings.ToLower(strings.TrimSpace(*patch.LogLevel))
	}
	if patch.DeviceTimeout != nil {
		next.DeviceTimeout = *patch.DeviceTimeout
	}
	if patch.DeployTimeout != nil {
		next.DeployTimeout = *patch.DeployTimeout
	}
	if err := validateTowerSettings(next); err != nil {
		return err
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

	for key, value := range map[string]string{
		"log_level":      next.LogLevel,
		"device_timeout": strconv.Itoa(next.DeviceTimeout),
		"deploy_timeout": strconv.Itoa(next.DeployTimeout),
	} {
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
		"log_level":           logger.LevelString(),
		"port":                t.cfg.Port,
		"deploy_available":    t.installer.Available(),
		"agent_builds":        t.dist.Builds(),
		"tailscale_available": t.tailnetClient.Available(),
		"tailscale_socket":    t.tailnetClient.Socket(),
	}
	if !lastAt.IsZero() {
		payload["last_maintenance_at"] = lastAt
	}
	if lastErr != nil {
		payload["last_maintenance_error"] = lastErr.Error()
	}
	return payload
}
