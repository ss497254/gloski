package master

import (
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/system"
)

func TestDeviceConditionsOfflineStopped(t *testing.T) {
	now := time.Now().UTC()
	d := &deployHandlers{access: map[string]deviceAccess{}}
	device := &fleet.Device{
		ID: "dev-1", Name: "ct", Status: fleet.StatusOffline,
		LastSeen: now.Add(-time.Hour), OfflineSince: &now, OfflineReason: "agent stopped",
		Deploy: &fleet.Deployment{Status: fleet.DeployStopped, UpdatedAt: now},
		Stats:  &system.Stats{},
	}
	byType := map[string]deviceCondition{}
	for _, cond := range d.deviceConditions(device) {
		byType[cond.Type] = cond
	}
	ready := byType["Ready"]
	if ready.Status != condFalse || ready.Reason != errcode.AgentStopped || ready.Action == nil || ready.Action.Kind != actionDeviceStart {
		t.Fatalf("Ready = %+v action=%+v", ready, ready.Action)
	}
	if ready.LastTransition == nil || !ready.LastTransition.Equal(now) {
		t.Fatalf("Ready last_transition = %v, want %v", ready.LastTransition, now)
	}
	if got := byType["SSHReachable"]; got.Status != condUnknown || got.Reason != "NotCheckedYet" {
		t.Fatalf("SSHReachable = %+v", got)
	}
	if got := byType["AgentBuildCurrent"]; got.Status != condUnknown {
		t.Fatalf("AgentBuildCurrent = %+v, want unknown when not connected", got)
	}
}

func TestDeviceConditionsMaster(t *testing.T) {
	d := &deployHandlers{access: map[string]deviceAccess{}}
	device := &fleet.Device{ID: "m", Master: true, Status: fleet.StatusOnline}
	byType := map[string]deviceCondition{}
	for _, cond := range d.deviceConditions(device) {
		byType[cond.Type] = cond
	}
	if byType["Ready"].Status != condTrue {
		t.Fatalf("master Ready = %+v", byType["Ready"])
	}
	if byType["SSHReachable"].Reason != "NotApplicable" {
		t.Fatalf("master SSHReachable = %+v", byType["SSHReachable"])
	}
}
