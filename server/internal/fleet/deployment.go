package fleet

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ss497254/gloski/internal/database"
)

// Deployment status values.
const (
	DeployPending = "pending"
	DeployRunning = "running"
	DeployStopped = "stopped"
	DeployFailed  = "failed"
)

// Deployment records how a device was provisioned over SSH. Tokens are never
// persisted here.
type Deployment struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Host        string    `json:"host"`
	User        string    `json:"user"`
	SSHPort     int       `json:"ssh_port"`
	MasterURL   string    `json:"master_url"`
	Status      string    `json:"status"`
	RemotePID   string    `json:"remote_pid,omitempty"`
	DeviceID    string    `json:"device_id,omitempty"`
	Error       string    `json:"error,omitempty"`
	ConnectDiag string    `json:"connect_diag,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// DeploymentStore persists SSH deployment records.
type DeploymentStore struct {
	db *sql.DB
}

// NewDeploymentStore creates a deployment store.
func NewDeploymentStore(db *database.Database) *DeploymentStore {
	return &DeploymentStore{db: db.DB()}
}

// ReplaceByHostPort stores deployment, reusing an existing record for the same
// SSH host and port. Two deployments for one machine would both be reinstalled
// when it went offline, each with its own deploy ID. Reusing the row keeps the
// ID and device link that the lifecycle and the enrolled device already use.
func (r *DeploymentStore) ReplaceByHostPort(deployment *Deployment) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	now := time.Now().UTC()
	deployment.UpdatedAt = now
	var oldID, deviceID string
	err = tx.QueryRow(`
		SELECT id, COALESCE(device_id, '')
		FROM deployments WHERE host = ? AND ssh_port = ?
		ORDER BY (device_id IS NOT NULL AND device_id <> '') DESC, created_at DESC LIMIT 1`,
		deployment.Host, deployment.SSHPort).Scan(&oldID, &deviceID)
	switch {
	case err == nil:
		deployment.ID = oldID
		if deployment.DeviceID == "" {
			deployment.DeviceID = deviceID
		}
		_, err = tx.Exec(`
			UPDATE deployments SET name = ?, ssh_user = ?, master_url = ?,
				status = ?, remote_pid = ?, device_id = ?, error = ?, connect_diag = ?, updated_at = ?
			WHERE id = ?`,
			deployment.Name, database.NullIfEmpty(deployment.User), deployment.MasterURL,
			deployment.Status, database.NullIfEmpty(deployment.RemotePID), database.NullIfEmpty(deployment.DeviceID),
			database.NullIfEmpty(deployment.Error), deployment.ConnectDiag, deployment.UpdatedAt, deployment.ID,
		)
	case errors.Is(err, sql.ErrNoRows):
		if deployment.CreatedAt.IsZero() {
			deployment.CreatedAt = now
		}
		_, err = tx.Exec(`
			INSERT INTO deployments
				(id, name, host, ssh_user, ssh_port, agent_port, master_url, status,
				 remote_pid, device_id, error, connect_diag, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)`,
			deployment.ID, deployment.Name, deployment.Host, deployment.User,
			deployment.SSHPort, deployment.MasterURL,
			deployment.Status, database.NullIfEmpty(deployment.RemotePID), database.NullIfEmpty(deployment.DeviceID),
			database.NullIfEmpty(deployment.Error), deployment.ConnectDiag, deployment.CreatedAt, deployment.UpdatedAt,
		)
	default:
		return err
	}
	if err != nil {
		return err
	}
	// Drop duplicates left behind by earlier versions so only one row can
	// drive the lifecycle for this host.
	if _, err := tx.Exec(`DELETE FROM deployments WHERE host = ? AND ssh_port = ? AND id <> ?`,
		deployment.Host, deployment.SSHPort, deployment.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// DeleteForDevice removes every deployment linked to a device, not just the
// one currently stored on the device row.
func (r *DeploymentStore) DeleteForDevice(deviceID string) error {
	_, err := r.db.Exec(`DELETE FROM deployments WHERE device_id = ?`, deviceID)
	return err
}

// Create inserts a new deployment.
func (r *DeploymentStore) Create(deployment *Deployment) error {
	now := time.Now().UTC()
	if deployment.CreatedAt.IsZero() {
		deployment.CreatedAt = now
	}
	if deployment.UpdatedAt.IsZero() {
		deployment.UpdatedAt = now
	}
	_, err := r.db.Exec(`
		INSERT INTO deployments
			(id, name, host, ssh_user, ssh_port, agent_port, master_url, status,
			 remote_pid, device_id, error, connect_diag, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)`,
		deployment.ID, deployment.Name, deployment.Host, deployment.User,
		deployment.SSHPort, deployment.MasterURL,
		deployment.Status, deployment.RemotePID, deployment.DeviceID,
		deployment.Error, deployment.ConnectDiag, deployment.CreatedAt, deployment.UpdatedAt,
	)
	return err
}

// Get returns a deployment by ID.
func (r *DeploymentStore) Get(id string) (*Deployment, error) {
	row := r.db.QueryRow(`
		SELECT id, name, host, COALESCE(ssh_user, ''), ssh_port,
		       master_url, status, COALESCE(remote_pid, ''), COALESCE(device_id, ''),
		       COALESCE(error, ''), COALESCE(connect_diag, ''), created_at, updated_at
		FROM deployments WHERE id = ?`, id)
	return scanDeployment(row)
}

// List returns deployments, newest first.
// ListByStatus returns deployments with one status, newest first. The
// dashboard only ever needs the failed ones, connect_diag text included.
func (r *DeploymentStore) ListByStatus(status string) ([]Deployment, error) {
	rows, err := r.db.Query(`
		SELECT id, name, host, COALESCE(ssh_user, ''), ssh_port,
		       master_url, status, COALESCE(remote_pid, ''), COALESCE(device_id, ''),
		       COALESCE(error, ''), COALESCE(connect_diag, ''), created_at, updated_at
		FROM deployments WHERE status = ? ORDER BY created_at DESC`, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Deployment
	for rows.Next() {
		deployment, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *deployment)
	}
	return result, rows.Err()
}

func (r *DeploymentStore) List() ([]Deployment, error) {
	rows, err := r.db.Query(`
		SELECT id, name, host, COALESCE(ssh_user, ''), ssh_port,
		       master_url, status, COALESCE(remote_pid, ''), COALESCE(device_id, ''),
		       COALESCE(error, ''), COALESCE(connect_diag, ''), created_at, updated_at
		FROM deployments ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []Deployment
	for rows.Next() {
		deployment, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, *deployment)
	}
	return result, rows.Err()
}

// SetStatus updates a deployment's status and optional error message.
func (r *DeploymentStore) SetStatus(id, status, errMsg string) error {
	result, err := r.db.Exec(`
		UPDATE deployments SET status = ?, error = ?, updated_at = ? WHERE id = ?`,
		status, database.NullIfEmpty(errMsg), time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	return rowsAffected(result, id)
}

// SetConnectDiag records the structured evidence collected when an installed
// agent never connected. A NULL value clears it.
func (r *DeploymentStore) SetConnectDiag(id string, diag string) error {
	result, err := r.db.Exec(`
		UPDATE deployments SET connect_diag = ?, updated_at = ? WHERE id = ?`,
		diag, time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	return rowsAffected(result, id)
}

// SetRunning marks a deployment as running with its remote PID.
func (r *DeploymentStore) SetRunning(id, pid string) error {
	result, err := r.db.Exec(`
		UPDATE deployments
		SET status = ?, remote_pid = ?, error = NULL, connect_diag = NULL, updated_at = ?
		WHERE id = ?`, DeployRunning, database.NullIfEmpty(pid), time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	return rowsAffected(result, id)
}

// SetStopped marks a deployment as stopped.
func (r *DeploymentStore) SetStopped(id string) error {
	result, err := r.db.Exec(`
		UPDATE deployments
		SET status = ?, remote_pid = NULL, error = NULL, updated_at = ?
		WHERE id = ?`, DeployStopped, time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	return rowsAffected(result, id)
}

// LinkDevice associates the deployment with the device that enrolled.
func (r *DeploymentStore) LinkDevice(id, deviceID string) error {
	result, err := r.db.Exec(`
		UPDATE deployments SET device_id = ?, updated_at = ? WHERE id = ?`,
		deviceID, time.Now().UTC(), id,
	)
	if err != nil {
		return err
	}
	return rowsAffected(result, id)
}

func scanDeployment(row database.RowScanner) (*Deployment, error) {
	var deployment Deployment
	err := row.Scan(
		&deployment.ID, &deployment.Name, &deployment.Host, &deployment.User,
		&deployment.SSHPort, &deployment.MasterURL,
		&deployment.Status, &deployment.RemotePID, &deployment.DeviceID,
		&deployment.Error, &deployment.ConnectDiag, &deployment.CreatedAt, &deployment.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &deployment, nil
}

func rowsAffected(result sql.Result, id string) error {
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("%w: %s", ErrDeploymentNotFound, id)
	}
	return nil
}

// ErrDeploymentNotFound is returned when a deployment ID does not exist.
var ErrDeploymentNotFound = errors.New("deployment not found")
