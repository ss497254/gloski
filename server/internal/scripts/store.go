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
	TimeoutSec       int
	ConfirmBeforeRun bool
	Exclusive        bool
	Params           []ScriptParam
	DeviceIDs        []string

	HealthcheckCommand     string
	HealthcheckIntervalSec int
	HealthcheckFailures    int
}

func normalizeParams(params []ScriptParam, scheduled bool) ([]ScriptParam, error) {
	if len(params) == 0 {
		return []ScriptParam{}, nil
	}
	// Param names are also the keys the dashboard sends back on a run, so
	// reject duplicates here rather than letting one silently shadow another.
	seen := make(map[string]bool, len(params))
	normalized := make([]ScriptParam, 0, len(params))
	for _, param := range params {
		name := strings.TrimSpace(param.Name)
		if !paramNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid parameter name %q (use uppercase letters, digits, underscores)", ErrInvalidScript, param.Name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate parameter name %q", ErrInvalidScript, name)
		}
		seen[name] = true
		if scheduled && param.Required && strings.TrimSpace(param.Default) == "" {
			return nil, fmt.Errorf("%w: scheduled script parameter %q must have a default value", ErrInvalidScript, name)
		}
		normalized = append(normalized, ScriptParam{
			Name:     name,
			Label:    strings.TrimSpace(param.Label),
			Default:  param.Default,
			Required: param.Required,
		})
	}
	return normalized, nil
}

func normalizeInput(in SaveInput) (SaveInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Command = strings.TrimSpace(in.Command)
	in.CWD = strings.TrimSpace(in.CWD)
	in.StopCommand = strings.TrimSpace(in.StopCommand)
	in.Schedule = strings.TrimSpace(in.Schedule)
	in.HealthcheckCommand = strings.TrimSpace(in.HealthcheckCommand)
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
	} else {
		in.HealthcheckCommand = ""
		in.HealthcheckIntervalSec = 0
		in.HealthcheckFailures = 0
	}
	if in.HealthcheckCommand == "" {
		in.HealthcheckIntervalSec = 0
		in.HealthcheckFailures = 0
	}
	if in.HealthcheckIntervalSec < 0 || in.HealthcheckIntervalSec > math.MaxInt32 || (in.HealthcheckIntervalSec > 0 && in.HealthcheckIntervalSec < MinHealthcheckIntervalSec) {
		return in, fmt.Errorf("%w: healthcheck_interval_sec must be 0 or between %d and %d", ErrInvalidScript, MinHealthcheckIntervalSec, math.MaxInt32)
	}
	if in.HealthcheckFailures < 0 {
		return in, fmt.Errorf("%w: healthcheck_failures must not be negative", ErrInvalidScript)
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
			 restart_policy, timeout_sec, confirm_before_run, exclusive, params_json,
			 healthcheck_command, healthcheck_interval_sec, healthcheck_failures,
			 created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, norm.Name, norm.Kind, norm.Command, norm.CWD, norm.StopCommand,
		norm.Schedule, norm.Enabled, norm.RestartPolicy,
		norm.TimeoutSec, norm.ConfirmBeforeRun, norm.Exclusive,
		string(paramsJSON), norm.HealthcheckCommand, norm.HealthcheckIntervalSec, norm.HealthcheckFailures,
		now, now,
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
		    timeout_sec = ?, confirm_before_run = ?, exclusive = ?, params_json = ?,
		    healthcheck_command = ?, healthcheck_interval_sec = ?, healthcheck_failures = ?,
		    updated_at = ?
		WHERE id = ?`,
		norm.Name, norm.Kind, norm.Command, norm.CWD, norm.StopCommand,
		norm.Schedule, norm.Enabled, norm.RestartPolicy,
		norm.TimeoutSec, norm.ConfirmBeforeRun, norm.Exclusive,
		string(paramsJSON), norm.HealthcheckCommand, norm.HealthcheckIntervalSec, norm.HealthcheckFailures,
		now, id,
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
	enabled, restart_policy, timeout_sec, confirm_before_run, exclusive, params_json,
	healthcheck_command, healthcheck_interval_sec, healthcheck_failures,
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
		&sc.Schedule, &sc.Enabled, &sc.RestartPolicy,
		&sc.TimeoutSec, &sc.ConfirmBeforeRun, &sc.Exclusive,
		&paramsJSON, &sc.HealthcheckCommand, &sc.HealthcheckIntervalSec, &sc.HealthcheckFailures,
		&lastScheduled, &sc.CreatedAt, &sc.UpdatedAt,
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
