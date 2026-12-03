package fleet

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/system"
)

func newTestService(t *testing.T) (*Registry, *database.Database) {
	t.Helper()

	db, err := database.Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	svc, err := NewRegistry(db, config.MasterConfig{
		JoinToken:         "test-join",
		DeviceTimeout:     45,
		HeartbeatInterval: 10,
	}, "test", t.TempDir())
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	return svc, db
}

func TestRegisterHeartbeatAndDelete(t *testing.T) {
	svc, _ := newTestService(t)

	if _, err := svc.Register(RegisterRequest{JoinToken: "wrong", Name: "alpha"}); !errors.Is(err, ErrInvalidJoinToken) {
		t.Fatalf("expected invalid join token, got %v", err)
	}

	resp, err := svc.Register(RegisterRequest{
		JoinToken: "test-join",
		Name:      "alpha",
		Hostname:  "alpha-host",
		Platform:  "linux/amd64",
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if resp.DeviceID == "" || resp.DeviceToken == "" {
		t.Fatal("registration response is missing credentials")
	}
	if resp.HeartbeatInterval != 10 {
		t.Fatalf("heartbeat interval = %d, want 10", resp.HeartbeatInterval)
	}

	list, err := svc.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("device count = %d, want 1", len(list))
	}
	if list[0].URL != "grpc://agent" {
		t.Fatalf("device URL = %q", list[0].URL)
	}
	if list[0].Status != StatusOnline {
		t.Fatalf("device status = %q, want online", list[0].Status)
	}

	if err := svc.Heartbeat("no-such-device", nil); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("expected unknown device, got %v", err)
	}

	if err := svc.Heartbeat(resp.DeviceID, &system.Stats{Hostname: "alpha-host"}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	updated, err := svc.Get(resp.DeviceID)
	if err != nil {
		t.Fatalf("get after heartbeat: %v", err)
	}
	if updated.Stats == nil || updated.Stats.Hostname != "alpha-host" {
		t.Fatalf("cached stats were not updated: %#v", updated.Stats)
	}

	// Re-enrolling the same name keeps the ID but rotates the token.
	rotated, err := svc.Register(RegisterRequest{
		JoinToken: "test-join",
		Name:      "alpha",
		URL:       "http://alpha.example:9100",
	})
	if err != nil {
		t.Fatalf("re-register: %v", err)
	}
	if rotated.DeviceID != resp.DeviceID {
		t.Fatalf("device ID changed: %q -> %q", resp.DeviceID, rotated.DeviceID)
	}
	if rotated.DeviceToken == resp.DeviceToken {
		t.Fatal("device token was not rotated")
	}

	if err := svc.Delete(rotated.DeviceID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := svc.Get(rotated.DeviceID); !errors.Is(err, ErrDeviceNotFound) {
		t.Fatalf("expected device to be gone, got %v", err)
	}
}

// Stats live only in the registry's memory. The database learns when a device
// was last heard from, and only once it goes offline.
func TestHeartbeatStaysInMemory(t *testing.T) {
	svc, _ := newTestService(t)
	resp, err := svc.Register(RegisterRequest{JoinToken: "test-join", Name: "alpha"})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := svc.Heartbeat(resp.DeviceID, &system.Stats{Hostname: "fresh"}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}

	// Readers see the heartbeat at once, but the row is not rewritten.
	if dev, err := svc.Get(resp.DeviceID); err != nil || dev.Stats == nil || dev.Stats.Hostname != "fresh" {
		t.Fatalf("live stats = %#v, %v", dev, err)
	}
	if stored, err := svc.store.Get(resp.DeviceID); err != nil || stored.Stats != nil {
		t.Fatalf("stored stats = %#v, %v; want none", stored.Stats, err)
	}
	before, err := svc.store.Get(resp.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := svc.Heartbeat(resp.DeviceID, nil); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}

	if err := svc.SetOffline(resp.DeviceID, "agent stream disconnected", time.Now()); err != nil {
		t.Fatalf("set offline: %v", err)
	}
	stored, err := svc.store.Get(resp.DeviceID)
	if err != nil || stored.Stats != nil {
		t.Fatalf("stored stats after offline = %#v, %v; want none", stored.Stats, err)
	}
	if !stored.LastSeen.After(before.LastSeen) {
		t.Fatalf("last seen was not saved when the device went offline: %v, was %v", stored.LastSeen, before.LastSeen)
	}
	// The live copy still shows the last known stats while the master runs.
	if dev, err := svc.Get(resp.DeviceID); err != nil || dev.Stats == nil || dev.Stats.Hostname != "fresh" {
		t.Fatalf("live stats after offline = %#v, %v", dev, err)
	}
	if stored.OfflineSince == nil || stored.OfflineReason == "" {
		t.Fatalf("offline fields were not kept: %#v", stored)
	}
}
