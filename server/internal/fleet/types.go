// Package fleet owns enrolled devices and master-side deployment records.
package fleet

import (
	"time"

	"github.com/ss497254/gloski/internal/system"
)

// Status values reported for a device.
const (
	StatusOnline  = "online"
	StatusOffline = "offline"
)

// Disconnect policy values controlling what an agent does if it loses the
// stream to the master for longer than DisconnectGraceSec.
const (
	DisconnectKeepRunning    = "keep_running"
	DisconnectStopAfterGrace = "stop_after_grace"
	DefaultDisconnectGrace   = 60
)

// Device is a machine enrolled with the control tower.
type Device struct {
	ID                 string        `json:"id"`
	Name               string        `json:"name"`
	URL                string        `json:"url"`
	Hostname           string        `json:"hostname"`
	Platform           string        `json:"platform"`
	Version            string        `json:"version"`
	Status             string        `json:"status"`
	Stats              *system.Stats `json:"stats,omitempty"`
	CreatedAt          time.Time     `json:"created_at"`
	LastSeen           time.Time     `json:"last_seen"`
	OnDisconnect       string        `json:"on_disconnect"`
	DisconnectGraceSec int           `json:"disconnect_grace_sec"`
	OfflineSince       *time.Time    `json:"offline_since,omitempty"`
	OfflineReason      string        `json:"offline_reason,omitempty"`
	Token              string        `json:"-"`
	// MachineID is the agent-reported hash of the machine identity.
	MachineID string `json:"-"`

	// DeployID links the device to a master-managed SSH deployment.
	DeployID string      `json:"deploy_id,omitempty"`
	Managed  bool        `json:"managed"`
	Master   bool        `json:"master"`
	Deploy   *Deployment `json:"deployment,omitempty"`
}

// RegisterRequest is sent by an agent the first time it starts.
type RegisterRequest struct {
	JoinToken string        `json:"join_token"`
	Name      string        `json:"name"`
	URL       string        `json:"url"`
	Hostname  string        `json:"hostname"`
	Platform  string        `json:"platform"`
	Version   string        `json:"version"`
	DeployID  string        `json:"deploy_id,omitempty"`
	Master    bool          `json:"master"`
	MachineID string        `json:"machine_id,omitempty"`
	Stats     *system.Stats `json:"stats,omitempty"`
}

// RegisterResponse is returned to a newly enrolled agent.
type RegisterResponse struct {
	DeviceID           string `json:"device_id"`
	DeviceToken        string `json:"device_token"`
	HeartbeatInterval  int    `json:"heartbeat_interval"`
	MasterVersion      string `json:"master_version,omitempty"`
	OnDisconnect       string `json:"on_disconnect,omitempty"`
	DisconnectGraceSec int    `json:"disconnect_grace_sec,omitempty"`
}

// HeartbeatRequest is sent periodically by an agent.
type HeartbeatRequest struct {
	Stats *system.Stats `json:"stats,omitempty"`
}

// Notification is a lightweight toast/alert pushed over the global WebSocket.
type Notification struct {
	Level    string `json:"level"` // info, success, warning, error
	Title    string `json:"title"`
	Message  string `json:"message,omitempty"`
	DeviceID string `json:"device_id,omitempty"`
	JobID    string `json:"job_id,omitempty"`
	ScriptID string `json:"script_id,omitempty"`
}

// Event is broadcast to fleet WebSocket subscribers.
type Event struct {
	Type         string        `json:"type"`
	Device       *Device       `json:"device,omitempty"`
	DeviceID     string        `json:"device_id,omitempty"`
	Devices      []Device      `json:"devices,omitempty"`
	Stats        *system.Stats `json:"stats,omitempty"`
	Job          any           `json:"job,omitempty"`
	JobID        string        `json:"job_id,omitempty"`
	Script       any           `json:"script,omitempty"`
	ScriptID     string        `json:"script_id,omitempty"`
	Delta        any           `json:"delta,omitempty"`
	Notification *Notification `json:"notification,omitempty"`
}
