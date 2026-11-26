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

func (t *Tower) loadTowerSettings() {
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
		switch key {
		case "log_level":
			if isValidLogLevel(val) {
				logger.SetLevel(logger.ParseLevel(val))
			}
		case "device_timeout":
			if sec, err := strconv.Atoi(val); err == nil && sec >= 5 && sec <= 86400 {
				t.fleetSvc.SetDeviceTimeout(sec)
			}
		case "deploy_timeout":
			if sec, err := strconv.Atoi(val); err == nil && sec >= 10 && sec <= 3600 {
				t.deployTimeoutSec.Store(int64(sec))
			}
		}
	}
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
	var lvl string
	if patch.LogLevel != nil {
		lvl = strings.ToLower(strings.TrimSpace(*patch.LogLevel))
		if !isValidLogLevel(lvl) {
			return fmt.Errorf("%w: log_level must be debug, info, warn, or error", errInvalidSetting)
		}
	}
	if patch.DeviceTimeout != nil {
		if *patch.DeviceTimeout < 5 || *patch.DeviceTimeout > 86400 {
			return fmt.Errorf("%w: device_timeout must be between 5 and 86400 seconds", errInvalidSetting)
		}
	}
	if patch.DeployTimeout != nil {
		if *patch.DeployTimeout < 10 || *patch.DeployTimeout > 3600 {
			return fmt.Errorf("%w: deploy_timeout must be between 10 and 3600 seconds", errInvalidSetting)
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

	if patch.LogLevel != nil {
		if err := upsert("log_level", lvl); err != nil {
			return err
		}
	}
	if patch.DeviceTimeout != nil {
		if err := upsert("device_timeout", strconv.Itoa(*patch.DeviceTimeout)); err != nil {
			return err
		}
	}
	if patch.DeployTimeout != nil {
		if err := upsert("deploy_timeout", strconv.Itoa(*patch.DeployTimeout)); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}

	if patch.LogLevel != nil {
		logger.SetLevel(logger.ParseLevel(lvl))
	}
	if patch.DeviceTimeout != nil {
		t.fleetSvc.SetDeviceTimeout(*patch.DeviceTimeout)
	}
	if patch.DeployTimeout != nil {
		t.deployTimeoutSec.Store(int64(*patch.DeployTimeout))
	}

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
