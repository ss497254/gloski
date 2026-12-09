package fleet

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/system"
)

// Errors returned by fleet registration and lookup.
var (
	// ErrInvalidJoinToken means the agent presented the wrong enrollment token.
	ErrInvalidJoinToken = errors.New("invalid join token")
	// ErrDeviceNotFound means no device has that ID or token.
	ErrDeviceNotFound = errors.New("device not found")
)

// Registry implements registration, heartbeats, and fleet queries.
type Registry struct {
	store       *Store
	deployments *DeploymentStore
	join        string
	timeoutNs   atomic.Int64
	interval    atomic.Int64
	version     string
	onChange    func()
	online      func(deviceID string) bool

	// live holds what heartbeats report. Heartbeats arrive every few seconds
	// per device, so they only touch memory. Stats are never written to the
	// database; only the last-seen time is, when a device goes offline or the
	// master stops. After a master restart a device has no stats until its
	// agent reports again.
	liveMu sync.Mutex
	live   map[string]*liveDevice
}

type liveDevice struct {
	stats    *system.Stats
	lastSeen time.Time
	savedAt  time.Time
}

// NewRegistry creates the fleet registry.
func NewRegistry(db *database.Database, cfg config.MasterConfig, version, dataDir string) (*Registry, error) {
	join, err := resolveJoinToken(cfg, dataDir)
	if err != nil {
		return nil, err
	}
	reg := &Registry{
		store:       NewStore(db),
		deployments: NewDeploymentStore(db),
		join:        join,
		version:     version,
		live:        make(map[string]*liveDevice),
	}
	reg.interval.Store(int64(cfg.HeartbeatInterval))
	reg.timeoutNs.Store(int64(time.Duration(cfg.DeviceTimeout) * time.Second))
	return reg, nil
}

// SetOnChange registers a callback invoked after a device changes.
func (r *Registry) SetOnChange(fn func()) {
	r.onChange = fn
}

// SetOnline supplies the live connection check. Once set, a device is online
// exactly while its agent stream is connected; without it, status falls back
// to how recently the device was seen.
func (r *Registry) SetOnline(fn func(deviceID string) bool) {
	r.online = fn
}

// Changed tells subscribers that device state changed outside the registry,
// such as an agent connecting or disconnecting.
func (r *Registry) Changed() {
	r.changed()
}

func (r *Registry) changed() {
	if r.onChange != nil {
		r.onChange()
	}
}

// Register enrolls an agent. Re-registering an existing name rotates its token.
func (r *Registry) Register(req RegisterRequest) (*RegisterResponse, error) {
	if !r.validJoinToken(req.JoinToken) {
		return nil, ErrInvalidJoinToken
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = strings.TrimSpace(req.Hostname)
	}
	if name == "" {
		name = "unnamed-device"
	}

	now := time.Now().UTC()
	dev := &Device{
		ID:        uuid.NewString(),
		Name:      name,
		URL:       deriveURL(req.URL),
		Token:     randomToken(),
		Hostname:  strings.TrimSpace(req.Hostname),
		Platform:  strings.TrimSpace(req.Platform),
		Version:   strings.TrimSpace(req.Version),
		DeployID:  strings.TrimSpace(req.DeployID),
		Master:    req.Master,
		MachineID: strings.TrimSpace(req.MachineID),
		Stats:     req.Stats,
		CreatedAt: now,
		LastSeen:  now,
	}

	if err := r.store.Upsert(dev); err != nil {
		return nil, fmt.Errorf("failed to save device: %w", err)
	}

	// Read back the canonical record (the ID may belong to an existing device).
	saved, err := r.store.Get(dev.ID)
	if err != nil {
		return nil, err
	}

	if saved.DeployID != "" {
		if err := r.deployments.LinkDevice(saved.DeployID, saved.ID); err != nil {
			logger.Warn("Failed to link deployment %s to device %s: %v", saved.DeployID, saved.ID, err)
		}
	}

	r.liveMu.Lock()
	r.live[saved.ID] = &liveDevice{stats: req.Stats, lastSeen: now, savedAt: now}
	r.liveMu.Unlock()

	// No change event here: the caller announces the device once its stream is
	// attached, so dashboards never see it enrolled but still offline.
	logger.Info("Device enrolled: %s (%s) at %s", saved.Name, saved.ID, saved.URL)

	return &RegisterResponse{
		DeviceID:          saved.ID,
		DeviceToken:       saved.Token,
		HeartbeatInterval: int(r.interval.Load()),
		MasterVersion:     r.version,
	}, nil
}

// Heartbeat records the latest stats of an enrolled device. Stats may be nil,
// which only refreshes when the device was last seen.
func (r *Registry) Heartbeat(deviceID string, stats *system.Stats) error {
	now := time.Now().UTC()
	r.liveMu.Lock()
	entry := r.live[deviceID]
	if entry == nil {
		r.liveMu.Unlock()
		return ErrDeviceNotFound
	}
	if stats != nil {
		entry.stats = stats
	}
	entry.lastSeen = now
	r.liveMu.Unlock()
	return nil
}

// saveLive writes when a device was last heard from to the database. It runs
// when a device goes offline and when the master stops, not on a timer.
func (r *Registry) saveLive(deviceID string) {
	r.liveMu.Lock()
	entry := r.live[deviceID]
	if entry == nil || !entry.lastSeen.After(entry.savedAt) {
		r.liveMu.Unlock()
		return
	}
	seen := entry.lastSeen
	entry.savedAt = seen
	r.liveMu.Unlock()

	if err := r.store.SaveLastSeen(deviceID, seen); err != nil {
		logger.Warn("Failed to save last-seen time for device %s: %v", deviceID, err)
	}
}

// List returns all devices with online/offline status applied.
func (r *Registry) List() ([]Device, error) {
	list, err := r.store.List()
	if err != nil {
		return nil, err
	}
	// One query for every deployment instead of one per device. If it fails
	// the devices are still returned, just without their deployment records.
	deployments, err := r.deployments.List()
	if err != nil {
		logger.Warn("Failed to load deployments for the device list: %v", err)
	}
	byID := make(map[string]*Deployment, len(deployments))
	for i := range deployments {
		byID[deployments[i].ID] = &deployments[i]
	}
	for i := range list {
		r.decorate(&list[i], byID[list[i].DeployID])
	}
	return list, nil
}

// Get returns one device with status applied.
func (r *Registry) Get(id string) (*Device, error) {
	dev, err := r.store.Get(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrDeviceNotFound
		}
		return nil, err
	}
	var deployment *Deployment
	if dev.DeployID != "" {
		deployment, _ = r.deployments.Get(dev.DeployID)
	}
	r.decorate(dev, deployment)
	return dev, nil
}

// Delete removes a device from the fleet.
func (r *Registry) Delete(id string) error {
	if err := r.store.Delete(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrDeviceNotFound
		}
		return err
	}
	r.liveMu.Lock()
	delete(r.live, id)
	r.liveMu.Unlock()
	logger.Info("Device removed: %s", id)
	r.changed()
	return nil
}

// CreateDeployment records a new SSH deployment.
func (r *Registry) CreateDeployment(deployment *Deployment) error {
	return r.deployments.Create(deployment)
}

// ReplaceDeployment stores a deployment, replacing any existing record for the
// same host and SSH port.
func (r *Registry) ReplaceDeployment(deployment *Deployment) error {
	err := r.deployments.ReplaceByHostPort(deployment)
	if err == nil {
		r.changed()
	}
	return err
}

// GetDeployment returns a deployment by ID.
func (r *Registry) GetDeployment(id string) (*Deployment, error) {
	return r.deployments.Get(id)
}

// ListDeployments returns all deployments, newest first.
func (r *Registry) ListDeployments() ([]Deployment, error) {
	return r.deployments.List()
}

// SetDeploymentStatus updates a deployment's status and optional error.
func (r *Registry) SetDeploymentStatus(id, status, errMsg string) error {
	err := r.deployments.SetStatus(id, status, errMsg)
	if err == nil {
		r.changed()
	}
	return err
}

// SetDeploymentConnectDiag records the structured evidence collected when an
// installed agent never connected.
func (r *Registry) SetDeploymentConnectDiag(id, diag string) error {
	err := r.deployments.SetConnectDiag(id, diag)
	if err == nil {
		r.changed()
	}
	return err
}

// SetDeploymentRunning marks a deployment as running with its remote PID.
func (r *Registry) SetDeploymentRunning(id, pid string) error {
	err := r.deployments.SetRunning(id, pid)
	if err == nil {
		r.changed()
	}
	return err
}

// SetDeploymentStopped marks a deployment as stopped.
func (r *Registry) SetDeploymentStopped(id string) error {
	err := r.deployments.SetStopped(id)
	if err == nil {
		r.changed()
	}
	return err
}

// DeleteDeployment removes a deployment record.
func (r *Registry) DeleteDeployment(id string) error {
	err := r.deployments.Delete(id)
	if err == nil {
		r.changed()
	}
	return err
}

// DeleteDeploymentsForDevice removes every deployment linked to a device, so
// an orphan row cannot reinstall the agent after the device was forgotten.
func (r *Registry) DeleteDeploymentsForDevice(deviceID string) error {
	err := r.deployments.DeleteForDevice(deviceID)
	if err == nil {
		r.changed()
	}
	return err
}

// HeartbeatInterval returns the advertised interval in seconds.
func (r *Registry) HeartbeatInterval() int {
	return int(r.interval.Load())
}

// SetHeartbeatInterval updates the advertised interval in seconds.
func (r *Registry) SetHeartbeatInterval(seconds int) {
	if seconds > 0 {
		r.interval.Store(int64(seconds))
	}
}

// DeviceTimeout returns the offline timeout in seconds.
func (r *Registry) DeviceTimeout() int {
	return int(time.Duration(r.timeoutNs.Load()) / time.Second)
}

// SetDeviceTimeout updates the offline timeout in seconds at runtime.
func (r *Registry) SetDeviceTimeout(seconds int) {
	if seconds <= 0 {
		return
	}
	r.timeoutNs.Store(int64(time.Duration(seconds) * time.Second))
}

// SaveLastSeen writes every device's unsaved last-seen time to the database.
// The master calls it once while stopping, so a restart does not show devices
// as last seen at the time they connected.
func (r *Registry) SaveLastSeen() {
	r.liveMu.Lock()
	ids := make([]string, 0, len(r.live))
	for id := range r.live {
		ids = append(ids, id)
	}
	r.liveMu.Unlock()
	for _, id := range ids {
		r.saveLive(id)
	}
}

// JoinToken returns the enrollment token agents must present.
func (r *Registry) JoinToken() string {
	return r.join
}

// SetOffline records when and why a device became unreachable.
func (r *Registry) SetOffline(id, reason string, since time.Time) error {
	r.saveLive(id)
	err := r.store.SetOffline(id, reason, since)
	if err == nil {
		r.changed()
	}
	return err
}

// ClearOffline clears offline status when an agent reconnects.
func (r *Registry) ClearOffline(id string) error {
	return r.store.ClearOffline(id)
}

// decorate applies live heartbeat state, online status and the deployment
// record (nil for a device that was not deployed over SSH).
func (r *Registry) decorate(dev *Device, deployment *Deployment) {
	r.liveMu.Lock()
	if entry := r.live[dev.ID]; entry != nil {
		if entry.stats != nil {
			dev.Stats = entry.stats
		}
		if entry.lastSeen.After(dev.LastSeen) {
			dev.LastSeen = entry.lastSeen
		}
	}
	r.liveMu.Unlock()
	switch {
	case r.online != nil && r.online(dev.ID):
		dev.Status = StatusOnline
		dev.OfflineSince = nil
		dev.OfflineReason = ""
	case r.online != nil:
		dev.Status = StatusOffline
	case dev.LastSeen.IsZero() || time.Since(dev.LastSeen) > time.Duration(r.timeoutNs.Load()):
		dev.Status = StatusOffline
	default:
		dev.Status = StatusOnline
	}
	if deployment != nil {
		dev.Managed = true
		dev.Deploy = deployment
	}
}

func (r *Registry) validJoinToken(token string) bool {
	if r.join == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(r.join)) == 1
}

// deriveURL keeps the agent's advertised label. Agents no longer expose HTTP.
func deriveURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "grpc://agent"
	}
	return strings.TrimRight(raw, "/")
}

func randomToken() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failure is unrecoverable for token generation.
		panic("failed to generate device token: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

func resolveJoinToken(cfg config.MasterConfig, dataDir string) (string, error) {
	if cfg.JoinToken != "" {
		return cfg.JoinToken, nil
	}

	path := filepath.Join(dataDir, "master-join-token")
	data, err := os.ReadFile(path)
	if err == nil {
		token := strings.TrimSpace(string(data))
		if token != "" {
			return token, nil
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("failed to read join token: %w", err)
	}

	token := randomToken()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0600); err != nil {
		return "", err
	}
	logger.Info("Generated master join token at %s", path)
	return token, nil
}

// Identity returns the ID and machine ID of an enrolled device by name. The
// boolean is false when no device has that name.
func (r *Registry) Identity(name string) (id, machineID string, found bool) {
	id, machineID, err := r.store.Identity(strings.TrimSpace(name))
	if err != nil {
		return "", "", false
	}
	return id, machineID, true
}
