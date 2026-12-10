package scripts

import (
	"database/sql"
	"encoding/json"
	"errors"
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

// requireOneRow folds an Exec and its affected-row check into one step: the
// exec error passes through, and zero affected rows means the row the caller
// named (script or target) does not exist.
func requireOneRow(res sql.Result, err error, notFound error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return notFound
	}
	return nil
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

// withTx runs work inside one transaction, rolling back on any error and
// committing otherwise. Create and Update share the shape: rewrite the
// script row, sync its targets, commit, then read the result back.
func (s *Store) withTx(work func(tx *sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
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

	err = s.withTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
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
		); err != nil {
			return err
		}
		for _, deviceID := range norm.DeviceIDs {
			if _, err := tx.Exec(`
				INSERT INTO script_targets (script_id, device_id, desired_state, status)
				VALUES (?, ?, ?, ?)`,
				id, deviceID, DesiredStopped, TargetIdle,
			); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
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

	err = s.withTx(func(tx *sql.Tx) error {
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
		if err := requireOneRow(res, err, ErrScriptNotFound); err != nil {
			return err
		}
		return syncTargetsTx(tx, id, norm.DeviceIDs)
	})
	if err != nil {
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
	if err := requireOneRow(res, err, ErrScriptNotFound); err != nil {
		return err
	}
	return nil
}

const scriptColumns = `id, name, kind, command, cwd, stop_command, schedule,
	enabled, restart_policy, timeout_sec, confirm_before_run, exclusive, params_json,
	healthcheck_command, healthcheck_interval_sec, healthcheck_failures,
	last_scheduled_at, created_at, updated_at`

func scanScript(row database.RowScanner) (*Script, error) {
	var script Script
	var paramsJSON string
	var lastScheduled sql.NullTime
	if err := row.Scan(
		&script.ID, &script.Name, &script.Kind, &script.Command, &script.CWD, &script.StopCommand,
		&script.Schedule, &script.Enabled, &script.RestartPolicy,
		&script.TimeoutSec, &script.ConfirmBeforeRun, &script.Exclusive,
		&paramsJSON, &script.HealthcheckCommand, &script.HealthcheckIntervalSec, &script.HealthcheckFailures,
		&lastScheduled, &script.CreatedAt, &script.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if strings.TrimSpace(paramsJSON) != "" {
		_ = json.Unmarshal([]byte(paramsJSON), &script.Params)
	}
	if script.Params == nil {
		script.Params = []ScriptParam{}
	}
	if lastScheduled.Valid {
		t := lastScheduled.Time
		script.LastScheduledAt = &t
	}
	script.Targets = []Target{}
	return &script, nil
}

// Get loads one script with its targets.
func (s *Store) Get(id string) (*Script, error) {
	row := s.db.QueryRow(`SELECT `+scriptColumns+` FROM scripts WHERE id = ?`, id)
	script, err := scanScript(row)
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
	script.Targets = targets
	return script, nil
}

// queryScripts scans scripts matching query (a full SELECT over scriptColumns),
// returning them with an ID-to-index map for attachTargets.
func (s *Store) queryScripts(query string, args ...any) ([]Script, map[string]int, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var list []Script
	byID := make(map[string]int)
	for rows.Next() {
		script, err := scanScript(rows)
		if err != nil {
			return nil, nil, err
		}
		byID[script.ID] = len(list)
		list = append(list, *script)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return list, byID, nil
}

// attachTargets fills in Targets for list from script_targets matching the
// optional WHERE fragment (empty means all targets).
func (s *Store) attachTargets(list []Script, byID map[string]int, where string, args ...any) error {
	if len(list) == 0 {
		return nil
	}
	query := `SELECT ` + targetColumns + ` FROM script_targets`
	if where != "" {
		query += ` WHERE ` + where
	}
	query += ` ORDER BY device_id ASC`
	tRows, err := s.db.Query(query, args...)
	if err != nil {
		return err
	}
	defer tRows.Close()
	for tRows.Next() {
		t, err := scanTarget(tRows)
		if err != nil {
			return err
		}
		if idx, ok := byID[t.ScriptID]; ok {
			list[idx].Targets = append(list[idx].Targets, *t)
		}
	}
	return tRows.Err()
}

// List returns all scripts with their targets, newest updated first.
func (s *Store) List() ([]Script, error) {
	list, byID, err := s.queryScripts(`SELECT ` + scriptColumns + ` FROM scripts ORDER BY name ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return []Script{}, nil
	}
	if err := s.attachTargets(list, byID, ""); err != nil {
		return nil, err
	}
	return list, nil
}

// ListForDevice returns all scripts assigned to deviceID (each with its target for deviceID).
func (s *Store) ListForDevice(deviceID string) ([]Script, error) {
	list, byID, err := s.queryScripts(
		`SELECT `+scriptColumns+` FROM scripts s JOIN script_targets t ON t.script_id = s.id WHERE t.device_id = ? ORDER BY s.name ASC, s.created_at ASC`,
		deviceID)
	if err != nil {
		return nil, err
	}
	if err := s.attachTargets(list, byID, "device_id = ?", deviceID); err != nil {
		return nil, err
	}
	if list == nil {
		list = []Script{}
	}
	return list, nil
}

// AnyExclusive reports whether any script in scriptIDs is marked exclusive.
func (s *Store) AnyExclusive(scriptIDs []string) (bool, error) {
	ids := uniqueNonEmpty(scriptIDs)
	if len(ids) == 0 {
		return false, nil
	}
	placeholders := database.Placeholders(len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM scripts WHERE exclusive = 1 AND id IN (`+placeholders+`)`, args...).Scan(&count)
	return count > 0, err
}
