package fleet

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/system"
)

// Store persists devices in SQLite.
type Store struct {
	db *sql.DB
}

// NewStore creates a device store.
func NewStore(db *database.Database) *Store {
	return &Store{db: db.DB()}
}

// Upsert inserts a new device or refreshes an existing one with the same name.
func (r *Store) Upsert(dev *Device) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var existingID string
	err = tx.QueryRow("SELECT id FROM devices WHERE name = ?", dev.Name).Scan(&existingID)
	switch {
	case err == sql.ErrNoRows:
		_, err = tx.Exec(`
			INSERT INTO devices
				(id, name, url, token, hostname, platform, version, stats_json,
				 deploy_id, master, machine_id, created_at, last_seen, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			dev.ID, dev.Name, dev.URL, dev.Token, dev.Hostname, dev.Platform, dev.Version,
			marshalStats(dev.Stats), nullable(dev.DeployID), dev.Master, nullable(dev.MachineID),
			dev.CreatedAt, dev.LastSeen, dev.LastSeen,
		)
	case err != nil:
		return err
	default:
		dev.ID = existingID
		_, err = tx.Exec(`
			UPDATE devices
			SET url = ?, token = ?, hostname = ?, platform = ?, version = ?,
			    stats_json = ?, deploy_id = COALESCE(NULLIF(?, ''), deploy_id),
			    master = ?, machine_id = COALESCE(NULLIF(?, ''), machine_id),
			    offline_since = NULL, offline_reason = '',
			    last_seen = ?, updated_at = ?
			WHERE id = ?`,
			dev.URL, dev.Token, dev.Hostname, dev.Platform, dev.Version,
			marshalStats(dev.Stats), dev.DeployID, dev.Master, dev.MachineID,
			dev.LastSeen, dev.LastSeen, dev.ID,
		)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

const deviceSelectColumns = `
	id, name, url, token, COALESCE(hostname, ''), COALESCE(platform, ''),
	COALESCE(version, ''), stats_json, COALESCE(deploy_id, ''), master,
	COALESCE(on_disconnect, 'keep_running'), COALESCE(disconnect_grace_sec, 60),
	offline_since, COALESCE(offline_reason, ''), created_at, last_seen`

// Get returns a device by ID.
func (r *Store) Get(id string) (*Device, error) {
	row := r.db.QueryRow(`SELECT `+deviceSelectColumns+` FROM devices WHERE id = ?`, id)
	return scanDevice(row)
}

// GetByToken returns a device by its private token.
func (r *Store) GetByToken(token string) (*Device, error) {
	row := r.db.QueryRow(`SELECT `+deviceSelectColumns+` FROM devices WHERE token = ?`, token)
	return scanDevice(row)
}

// List returns all devices, oldest first.
func (r *Store) List() ([]Device, error) {
	rows, err := r.db.Query(`SELECT ` + deviceSelectColumns + ` FROM devices ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Device
	for rows.Next() {
		dev, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *dev)
	}
	return result, rows.Err()
}

// UpdateHeartbeat refreshes liveness and cached stats for a device.
func (r *Store) UpdateHeartbeat(id string, stats *system.Stats, at time.Time) error {
	_, err := r.db.Exec(`
		UPDATE devices
		SET last_seen = ?, updated_at = ?, stats_json = ?,
		    offline_since = NULL, offline_reason = ''
		WHERE id = ?`, at, at, marshalStats(stats), id,
	)
	return err
}

// SetOffline records when and why a device went offline. If offline_since is
// already set, the earlier timestamp is preserved unless zero.
func (r *Store) SetOffline(id, reason string, since time.Time) error {
	_, err := r.db.Exec(`
		UPDATE devices
		SET offline_since = COALESCE(offline_since, ?),
		    offline_reason = ?,
		    updated_at = ?
		WHERE id = ?`, since.UTC(), reason, time.Now().UTC(), id)
	return err
}

// ClearOffline clears offline tracking when a device connects.
func (r *Store) ClearOffline(id string) error {
	_, err := r.db.Exec(`
		UPDATE devices
		SET offline_since = NULL, offline_reason = '', updated_at = ?
		WHERE id = ?`, time.Now().UTC(), id)
	return err
}

// SetDisconnectPolicy stores a device's disconnect behavior and grace window.
func (r *Store) SetDisconnectPolicy(id, policy string, graceSec int) error {
	res, err := r.db.Exec(`
		UPDATE devices
		SET on_disconnect = ?, disconnect_grace_sec = ?, updated_at = ?
		WHERE id = ?`, policy, graceSec, time.Now().UTC(), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// Delete removes a device.
func (r *Store) Delete(id string) error {
	res, err := r.db.Exec("DELETE FROM devices WHERE id = ?", id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

type scanner interface {
	Scan(dest ...interface{}) error
}

func scanDevice(row scanner) (*Device, error) {
	var dev Device
	var statsJSON sql.NullString
	var lastSeen sql.NullTime
	var offlineSince sql.NullTime
	err := row.Scan(
		&dev.ID, &dev.Name, &dev.URL, &dev.Token, &dev.Hostname, &dev.Platform,
		&dev.Version, &statsJSON, &dev.DeployID, &dev.Master,
		&dev.OnDisconnect, &dev.DisconnectGraceSec, &offlineSince, &dev.OfflineReason,
		&dev.CreatedAt, &lastSeen,
	)
	if err != nil {
		return nil, err
	}
	if dev.OnDisconnect == "" {
		dev.OnDisconnect = DisconnectKeepRunning
	}
	if dev.DisconnectGraceSec <= 0 {
		dev.DisconnectGraceSec = DefaultDisconnectGrace
	}
	if offlineSince.Valid {
		t := offlineSince.Time
		dev.OfflineSince = &t
	}
	if lastSeen.Valid {
		dev.LastSeen = lastSeen.Time
	} else {
		dev.LastSeen = dev.CreatedAt
	}
	if statsJSON.Valid && statsJSON.String != "" {
		var stats system.Stats
		if err := json.Unmarshal([]byte(statsJSON.String), &stats); err == nil {
			dev.Stats = &stats
		}
	}
	return &dev, nil
}

func marshalStats(stats *system.Stats) string {
	if stats == nil {
		return ""
	}
	data, err := json.Marshal(stats)
	if err != nil {
		return ""
	}
	return string(data)
}

// String renders a device as "name (id)" for logs.
func (d *Device) String() string {
	return fmt.Sprintf("%s (%s)", d.Name, d.ID)
}

// Identity returns the ID and machine ID of the device with this name.
func (r *Store) Identity(name string) (id, machineID string, err error) {
	var machine sql.NullString
	err = r.db.QueryRow("SELECT id, machine_id FROM devices WHERE name = ?", name).Scan(&id, &machine)
	return id, machine.String, err
}
