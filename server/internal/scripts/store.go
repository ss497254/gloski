package scripts

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/logger"
)

// Store persists scripts and per-device targets in the master SQLite database.
type Store struct {
	db *sql.DB
}

// NewStore creates a script store.
func NewStore(db *database.Database) *Store {
	return &Store{db: db.DB()}
}

// SaveInput defines fields used to create or update a script.
type SaveInput struct {
	Name             string
	Kind             string
	Command          string
	CWD              string
	StopCommand      string
	Schedule         string
	Enabled          bool
	RestartPolicy    string
	KillOnAgentExit  bool
	OnDisconnect     string
	TimeoutSec       int
	ConfirmBeforeRun bool
	Exclusive        bool
	Params           []ScriptParam
	DeviceIDs        []string
}

func normalizeParams(params []ScriptParam, scheduled bool) ([]ScriptParam, error) {
	if len(params) == 0 {
		return []ScriptParam{}, nil
	}
	seen := make(map[string]bool, len(params))
	out := make([]ScriptParam, 0, len(params))
	for _, p := range params {
		name := strings.TrimSpace(p.Name)
		if !paramNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid parameter name %q (use uppercase letters, digits, underscores)", ErrInvalidScript, p.Name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate parameter name %q", ErrInvalidScript, name)
		}
		seen[name] = true
		if scheduled && p.Required && strings.TrimSpace(p.Default) == "" {
			return nil, fmt.Errorf("%w: scheduled script parameter %q must have a default value", ErrInvalidScript, name)
		}
		out = append(out, ScriptParam{
			Name:     name,
			Label:    strings.TrimSpace(p.Label),
			Default:  p.Default,
			Required: p.Required,
		})
	}
	return out, nil
}

func normalizeInput(in SaveInput) (SaveInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Command = strings.TrimSpace(in.Command)
	in.CWD = strings.TrimSpace(in.CWD)
	in.StopCommand = strings.TrimSpace(in.StopCommand)
	in.Schedule = strings.TrimSpace(in.Schedule)
	if in.Name == "" {
		return in, fmt.Errorf("%w: name is required", ErrInvalidScript)
	}
	if in.Command == "" {
		return in, fmt.Errorf("%w: command is required", ErrInvalidScript)
	}
	if in.Kind == "" {
		in.Kind = KindTask
	}
	if in.Kind != KindTask && in.Kind != KindService {
		return in, fmt.Errorf("%w: invalid kind %q", ErrInvalidScript, in.Kind)
	}
	if in.Kind == KindService {
		in.Schedule = ""
		in.TimeoutSec = 0
		in.ConfirmBeforeRun = false
		in.Exclusive = false
		in.Params = nil
	}
	if in.TimeoutSec < 0 || in.TimeoutSec > math.MaxInt32 {
		return in, fmt.Errorf("%w: timeout_sec must be between 0 and %d", ErrInvalidScript, math.MaxInt32)
	}
	if err := ValidateSchedule(in.Schedule); err != nil {
		return in, fmt.Errorf("%w: %v", ErrInvalidScript, err)
	}
	normParams, err := normalizeParams(in.Params, in.Kind == KindTask && in.Schedule != "")
	if err != nil {
		return in, err
	}
	in.Params = normParams
	if in.RestartPolicy == "" {
		if in.Kind == KindService {
			in.RestartPolicy = RestartOnFailure
		} else {
			in.RestartPolicy = RestartNever
		}
	}
	switch in.RestartPolicy {
	case RestartNever, RestartOnFailure, RestartAlways:
	default:
		return in, fmt.Errorf("%w: invalid restart policy %q", ErrInvalidScript, in.RestartPolicy)
	}
	if in.OnDisconnect == "" {
		in.OnDisconnect = DisconnectInherit
	}
	switch in.OnDisconnect {
	case DisconnectInherit, DisconnectKeepRunning, DisconnectStopAfterGrace:
	default:
		return in, fmt.Errorf("%w: invalid on_disconnect policy %q", ErrInvalidScript, in.OnDisconnect)
	}
	in.DeviceIDs = uniqueNonEmpty(in.DeviceIDs)
	return in, nil
}

func uniqueNonEmpty(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// Create stores a new script and its target rows.
func (s *Store) Create(in SaveInput) (*Script, error) {
	norm, err := normalizeInput(in)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := uuid.NewString()

	paramsJSON, err := json.Marshal(norm.Params)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		INSERT INTO scripts
			(id, name, kind, command, cwd, stop_command, schedule, enabled,
			 restart_policy, kill_on_agent_exit, on_disconnect,
			 timeout_sec, confirm_before_run, exclusive, params_json,
			 created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, norm.Name, norm.Kind, norm.Command, norm.CWD, norm.StopCommand,
		norm.Schedule, norm.Enabled, norm.RestartPolicy, norm.KillOnAgentExit,
		norm.OnDisconnect, norm.TimeoutSec, norm.ConfirmBeforeRun, norm.Exclusive,
		string(paramsJSON), now, now,
	)
	if err != nil {
		return nil, err
	}
	for _, deviceID := range norm.DeviceIDs {
		if _, err := tx.Exec(`
			INSERT INTO script_targets (script_id, device_id, desired_state, status)
			VALUES (?, ?, ?, ?)`,
			id, deviceID, DesiredStopped, TargetIdle,
		); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(id)
}

// Update replaces a script's definition and synchronizes its target list.
func (s *Store) Update(id string, in SaveInput) (*Script, error) {
	norm, err := normalizeInput(in)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()

	paramsJSON, err := json.Marshal(norm.Params)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`
		UPDATE scripts
		SET name = ?, kind = ?, command = ?, cwd = ?, stop_command = ?,
		    schedule = ?, enabled = ?, restart_policy = ?,
		    kill_on_agent_exit = ?, on_disconnect = ?,
		    timeout_sec = ?, confirm_before_run = ?, exclusive = ?, params_json = ?,
		    updated_at = ?
		WHERE id = ?`,
		norm.Name, norm.Kind, norm.Command, norm.CWD, norm.StopCommand,
		norm.Schedule, norm.Enabled, norm.RestartPolicy, norm.KillOnAgentExit,
		norm.OnDisconnect, norm.TimeoutSec, norm.ConfirmBeforeRun, norm.Exclusive,
		string(paramsJSON), now, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrScriptNotFound
	}

	if err := syncTargetsTx(tx, id, norm.DeviceIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(id)
}

func syncTargetsTx(tx *sql.Tx, scriptID string, wanted []string) error {
	keep := make(map[string]bool, len(wanted))
	for _, id := range wanted {
		keep[id] = true
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO script_targets (script_id, device_id, desired_state, status)
			VALUES (?, ?, ?, ?)`,
			scriptID, id, DesiredStopped, TargetIdle,
		); err != nil {
			return err
		}
	}

	rows, err := tx.Query(`SELECT device_id FROM script_targets WHERE script_id = ?`, scriptID)
	if err != nil {
		return err
	}
	var remove []string
	for rows.Next() {
		var deviceID string
		if err := rows.Scan(&deviceID); err != nil {
			rows.Close()
			return err
		}
		if !keep[deviceID] {
			remove = append(remove, deviceID)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, deviceID := range remove {
		if _, err := tx.Exec(`DELETE FROM script_targets WHERE script_id = ? AND device_id = ?`, scriptID, deviceID); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes a script and its targets.
func (s *Store) Delete(id string) error {
	res, err := s.db.Exec(`DELETE FROM scripts WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrScriptNotFound
	}
	return nil
}

const scriptColumns = `id, name, kind, command, cwd, stop_command, schedule,
	enabled, restart_policy, kill_on_agent_exit, on_disconnect,
	timeout_sec, confirm_before_run, exclusive, params_json,
	last_scheduled_at, created_at, updated_at`

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanScript(row rowScanner) (*Script, error) {
	var sc Script
	var paramsJSON string
	var lastScheduled sql.NullTime
	if err := row.Scan(
		&sc.ID, &sc.Name, &sc.Kind, &sc.Command, &sc.CWD, &sc.StopCommand,
		&sc.Schedule, &sc.Enabled, &sc.RestartPolicy, &sc.KillOnAgentExit,
		&sc.OnDisconnect, &sc.TimeoutSec, &sc.ConfirmBeforeRun, &sc.Exclusive,
		&paramsJSON, &lastScheduled, &sc.CreatedAt, &sc.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if strings.TrimSpace(paramsJSON) != "" {
		_ = json.Unmarshal([]byte(paramsJSON), &sc.Params)
	}
	if sc.Params == nil {
		sc.Params = []ScriptParam{}
	}
	if lastScheduled.Valid {
		t := lastScheduled.Time
		sc.LastScheduledAt = &t
	}
	sc.Targets = []Target{}
	return &sc, nil
}

const targetColumns = `script_id, device_id, desired_state, status, current_job_id,
	command_override, cwd_override, consecutive_failures, next_restart_at, last_run_at, last_status, last_error`

func scanTarget(row rowScanner) (*Target, error) {
	var t Target
	var nextRestart, lastRun sql.NullTime
	if err := row.Scan(
		&t.ScriptID, &t.DeviceID, &t.DesiredState, &t.Status, &t.CurrentJobID,
		&t.CommandOverride, &t.CWDOverride, &t.ConsecutiveFailures, &nextRestart, &lastRun, &t.LastStatus, &t.LastError,
	); err != nil {
		return nil, err
	}
	if nextRestart.Valid {
		v := nextRestart.Time
		t.NextRestartAt = &v
	}
	if lastRun.Valid {
		v := lastRun.Time
		t.LastRunAt = &v
	}
	return &t, nil
}

// Get loads one script with its targets.
func (s *Store) Get(id string) (*Script, error) {
	row := s.db.QueryRow(`SELECT `+scriptColumns+` FROM scripts WHERE id = ?`, id)
	sc, err := scanScript(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrScriptNotFound
		}
		return nil, err
	}
	targets, err := s.targetsForScript(id)
	if err != nil {
		return nil, err
	}
	sc.Targets = targets
	return sc, nil
}

// List returns all scripts with their targets, newest updated first.
func (s *Store) List() ([]Script, error) {
	rows, err := s.db.Query(`SELECT ` + scriptColumns + ` FROM scripts ORDER BY name ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Script
	byID := make(map[string]int)
	for rows.Next() {
		sc, err := scanScript(rows)
		if err != nil {
			return nil, err
		}
		byID[sc.ID] = len(list)
		list = append(list, *sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return []Script{}, nil
	}

	tRows, err := s.db.Query(`SELECT ` + targetColumns + ` FROM script_targets ORDER BY device_id ASC`)
	if err != nil {
		return nil, err
	}
	defer tRows.Close()
	for tRows.Next() {
		t, err := scanTarget(tRows)
		if err != nil {
			return nil, err
		}
		if idx, ok := byID[t.ScriptID]; ok {
			list[idx].Targets = append(list[idx].Targets, *t)
		}
	}
	return list, tRows.Err()
}

// ListForDevice returns all scripts assigned to deviceID (each with its target for deviceID).
func (s *Store) ListForDevice(deviceID string) ([]Script, error) {
	all, err := s.List()
	if err != nil {
		return nil, err
	}
	out := []Script{}
	for _, sc := range all {
		for _, t := range sc.Targets {
			if t.DeviceID == deviceID {
				copyScript := sc
				copyScript.Targets = []Target{t}
				out = append(out, copyScript)
				break
			}
		}
	}
	return out, nil
}

func (s *Store) targetsForScript(scriptID string) ([]Target, error) {
	rows, err := s.db.Query(`SELECT `+targetColumns+` FROM script_targets WHERE script_id = ? ORDER BY device_id ASC`, scriptID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := []Target{}
	for rows.Next() {
		t, err := scanTarget(rows)
		if err != nil {
			return nil, err
		}
		targets = append(targets, *t)
	}
	return targets, rows.Err()
}

// GetTarget returns a single script/device target.
func (s *Store) GetTarget(scriptID, deviceID string) (*Target, error) {
	row := s.db.QueryRow(`SELECT `+targetColumns+` FROM script_targets WHERE script_id = ? AND device_id = ?`, scriptID, deviceID)
	t, err := scanTarget(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrTargetNotFound
		}
		return nil, err
	}
	return t, nil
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
			SET desired_state = ?, consecutive_failures = 0, next_restart_at = NULL, last_error = ''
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
		for _, t := range sc.Targets {
			if !sc.Enabled && t.DesiredState == DesiredStopped &&
				t.Status != TargetRunning && t.Status != TargetRestarting && t.Status != TargetBackoff {
				continue
			}
			out = append(out, ServiceTarget{Script: sc, Target: t})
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

// AnyExclusive reports whether any script in scriptIDs is marked exclusive.
func (s *Store) AnyExclusive(scriptIDs []string) (bool, error) {
	ids := uniqueNonEmpty(scriptIDs)
	if len(ids) == 0 {
		return false, nil
	}
	placeholders := strings.Repeat("?,", len(ids))
	placeholders = placeholders[:len(placeholders)-1]
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM scripts WHERE exclusive = 1 AND id IN (`+placeholders+`)`, args...).Scan(&count)
	return count > 0, err
}
