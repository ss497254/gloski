package fleet

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/ss497254/gloski/internal/database"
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
				(id, name, url, token, hostname, platform, version,
				 deploy_id, master, machine_id, created_at, last_seen, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			dev.ID, dev.Name, dev.URL, dev.Token, dev.Hostname, dev.Platform, dev.Version,
			database.NullIfEmpty(dev.DeployID), dev.Master, database.NullIfEmpty(dev.MachineID),
			dev.CreatedAt, dev.LastSeen, dev.LastSeen,
		)
	case err != nil:
		return err
	default:
		dev.ID = existingID
		_, err = tx.Exec(`
			UPDATE devices
			SET url = ?, token = ?, hostname = ?, platform = ?, version = ?,
			    deploy_id = COALESCE(NULLIF(?, ''), deploy_id),
			    master = ?, machine_id = COALESCE(NULLIF(?, ''), machine_id),
			    offline_since = NULL, offline_reason = '',
			    last_seen = ?, updated_at = ?
			WHERE id = ?`,
			dev.URL, dev.Token, dev.Hostname, dev.Platform, dev.Version,
			dev.DeployID, dev.Master, dev.MachineID,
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
	COALESCE(version, ''), COALESCE(deploy_id, ''), master,
	offline_since, COALESCE(offline_reason, ''), created_at, last_seen`

// Get returns a device by ID.
func (r *Store) Get(id string) (*Device, error) {
	row := r.db.QueryRow(`SELECT `+deviceSelectColumns+` FROM devices WHERE id = ?`, id)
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

// SaveLastSeen stores when a device was last heard from. Stats are never
// stored: they live in the registry's memory only. It leaves the offline
// fields alone: registration clears them, and this also runs just before a
// device is marked offline.
func (r *Store) SaveLastSeen(id string, at time.Time) error {
	_, err := r.db.Exec(`
		UPDATE devices
		SET last_seen = ?, updated_at = ?
		WHERE id = ?`, at, at, id,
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
	var lastSeen sql.NullTime
	var offlineSince sql.NullTime
	err := row.Scan(
		&dev.ID, &dev.Name, &dev.URL, &dev.Token, &dev.Hostname, &dev.Platform,
		&dev.Version, &dev.DeployID, &dev.Master,
		&offlineSince, &dev.OfflineReason,
		&dev.CreatedAt, &lastSeen,
	)
	if err != nil {
		return nil, err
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
	return &dev, nil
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
