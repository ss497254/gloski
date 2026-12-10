package scripts

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/logger"
)

const targetColumns = `script_id, device_id, desired_state, status, current_job_id,
	command_override, cwd_override, consecutive_failures, next_restart_at, last_run_at, last_status, last_error,
	last_health_at, health_failures, health_error`

func scanTarget(row rowScanner) (*Target, error) {
	var target Target
	var nextRestart, lastRun, lastHealth sql.NullTime
	if err := row.Scan(
		&target.ScriptID, &target.DeviceID, &target.DesiredState, &target.Status, &target.CurrentJobID,
		&target.CommandOverride, &target.CWDOverride, &target.ConsecutiveFailures, &nextRestart, &lastRun, &target.LastStatus, &target.LastError,
		&lastHealth, &target.HealthFailures, &target.HealthError,
	); err != nil {
		return nil, err
	}
	if nextRestart.Valid {
		v := nextRestart.Time
		target.NextRestartAt = &v
	}
	if lastRun.Valid {
		v := lastRun.Time
		target.LastRunAt = &v
	}
	if lastHealth.Valid {
		v := lastHealth.Time
		target.LastHealthAt = &v
	}
	return &target, nil
}

func (s *Store) targetsForScript(scriptID string) ([]Target, error) {
	rows, err := s.db.Query(`SELECT `+targetColumns+` FROM script_targets WHERE script_id = ? ORDER BY device_id ASC`, scriptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []Target{}
	for rows.Next() {
		target, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		targets = append(targets, *target)
	}
	return targets, rows.Err()
}

// GetTarget returns a single script/device target.
func (s *Store) GetTarget(scriptID, deviceID string) (*Target, error) {
	row := s.db.QueryRow(`SELECT `+targetColumns+` FROM script_targets WHERE script_id = ? AND device_id = ?`, scriptID, deviceID)
	target, err := scanTarget(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTargetNotFound
		}
		return nil, err
	}
	return target, nil
}

// UpdateTargetOverrides stores per-device command/cwd overrides on a script target.
func (s *Store) UpdateTargetOverrides(scriptID, deviceID, commandOverride, cwdOverride string) error {
	res, err := s.db.Exec(`
		UPDATE script_targets SET command_override = ?, cwd_override = ?
		WHERE script_id = ? AND device_id = ?`,
		strings.TrimSpace(commandOverride), strings.TrimSpace(cwdOverride), scriptID, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTargetNotFound
	}
	return nil
}

// SetTargetDesiredState updates desired_state (and optionally resets failure/backoff state on start).
func (s *Store) SetTargetDesiredState(scriptID, deviceID, desiredState string, resetFailures bool) error {
	if resetFailures {
		res, err := s.db.Exec(`
			UPDATE script_targets
			SET desired_state = ?, consecutive_failures = 0, next_restart_at = NULL, last_error = '',
			    health_failures = 0, health_error = '', last_health_at = NULL
			WHERE script_id = ? AND device_id = ?`,
			desiredState, scriptID, deviceID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrTargetNotFound
		}
		return nil
	}
	res, err := s.db.Exec(`
		UPDATE script_targets SET desired_state = ? WHERE script_id = ? AND device_id = ?`,
		desiredState, scriptID, deviceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTargetNotFound
	}
	return nil
}

// UpdateTargetRuntime updates runtime columns for a target.
func (s *Store) UpdateTargetRuntime(scriptID, deviceID string, patch TargetPatch) error {
	sets := []string{}
	args := []interface{}{}
	if patch.Status != "" {
		sets = append(sets, "status = ?")
		args = append(args, patch.Status)
	}
	if patch.CurrentJobID != nil {
		sets = append(sets, "current_job_id = ?")
		args = append(args, *patch.CurrentJobID)
	}
	if patch.ConsecutiveFailures != nil {
		sets = append(sets, "consecutive_failures = ?")
		args = append(args, *patch.ConsecutiveFailures)
	}
	if patch.NextRestartAt != nil {
		sets = append(sets, "next_restart_at = ?")
		if *patch.NextRestartAt == nil {
			args = append(args, nil)
		} else {
			args = append(args, (*patch.NextRestartAt).UTC())
		}
	}
	if patch.LastRunAt != nil {
		sets = append(sets, "last_run_at = ?")
		args = append(args, patch.LastRunAt.UTC())
	}
	if patch.LastStatus != nil {
		sets = append(sets, "last_status = ?")
		args = append(args, *patch.LastStatus)
	}
	if patch.LastError != nil {
		sets = append(sets, "last_error = ?")
		args = append(args, *patch.LastError)
	}
	if patch.LastHealthAt != nil {
		sets = append(sets, "last_health_at = ?")
		args = append(args, patch.LastHealthAt.UTC())
	}
	if patch.HealthFailures != nil {
		sets = append(sets, "health_failures = ?")
		args = append(args, *patch.HealthFailures)
	}
	if patch.HealthError != nil {
		sets = append(sets, "health_error = ?")
		args = append(args, *patch.HealthError)
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, scriptID, deviceID)
	res, err := s.db.Exec(`UPDATE script_targets SET `+strings.Join(sets, ", ")+` WHERE script_id = ? AND device_id = ?`, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrTargetNotFound
	}
	return nil
}

// ListServiceTargets returns every target belonging to a service script,
// including disabled services that still have an active or desired run so the
// reconciler can stop them cleanly.
func (s *Store) ListServiceTargets() ([]ServiceTarget, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var out []ServiceTarget
	for _, sc := range all {
		if sc.Kind != KindService {
			continue
		}
		for _, target := range sc.Targets {
			if !sc.Enabled && target.DesiredState == DesiredStopped &&
				target.Status != TargetRunning && target.Status != TargetRestarting && target.Status != TargetBackoff {
				continue
			}
			out = append(out, ServiceTarget{Script: sc, Target: target})
		}
	}
	return out, nil
}

// ListDueScheduled returns enabled task scripts whose schedule is due at now.
func (s *Store) ListDueScheduled(now time.Time) ([]Script, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	var out []Script
	for _, sc := range all {
		if sc.Kind != KindTask || !sc.Enabled || strings.TrimSpace(sc.Schedule) == "" {
			continue
		}
		due, err := Due(sc.Schedule, sc.LastScheduledAt, now)
		if err != nil {
			logger.Warn("Scheduled script %s skipped: invalid schedule %q: %v", sc.ID, sc.Schedule, err)
			continue
		}
		if !due {
			continue
		}
		out = append(out, sc)
	}
	return out, nil
}

// MarkScheduled records when a scheduled script was last triggered.
func (s *Store) MarkScheduled(scriptID string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE scripts SET last_scheduled_at = ? WHERE id = ?`, at.UTC(), scriptID)
	return err
}
