package master

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/scripts"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func seedOfflineDevice(t *testing.T, tower *Tower, name, reason string) *fleet.Device {
	t.Helper()
	resp, err := tower.fleetSvc.Register(fleet.RegisterRequest{
		JoinToken: tower.JoinToken(),
		Name:      name,
		Hostname:  name,
		Platform:  "linux/amd64",
		Version:   "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.fleetSvc.SetOffline(resp.DeviceID, reason, time.Now().UTC().Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	dev, err := tower.fleetSvc.Get(resp.DeviceID)
	if err != nil {
		t.Fatal(err)
	}
	return dev
}

func TestBackupMasterAndSelfTest(t *testing.T) {
	tower := newRoutesTower(t)
	if err := tower.backupMaster(); err != nil {
		t.Fatal(err)
	}
	name, _, found := latestBackup(tower.cfg.DataDir)
	if !found {
		t.Fatal("expected backup directory")
	}
	backupPath := filepath.Join(tower.cfg.DataDir, backupDirName, name)
	if _, err := os.Stat(filepath.Join(backupPath, "master.db")); err != nil {
		t.Fatalf("backup missing master.db: %v", err)
	}
	if _, err := os.Stat(filepath.Join(backupPath, "master-join-token")); err != nil {
		t.Fatalf("backup missing master-join-token: %v", err)
	}

	// Self-test should report backups as ok.
	res := tower.selfTest(context.Background())
	var foundLine *selfTestLine
	for i := range res.Lines {
		if res.Lines[i].Key == "backups" {
			foundLine = &res.Lines[i]
			break
		}
	}
	if foundLine == nil || foundLine.Status != diagOK {
		t.Fatalf("unexpected backups self-test line: %+v", foundLine)
	}

	// Retention caps at maxBackupsKept.
	root := filepath.Join(tower.cfg.DataDir, backupDirName)
	for i := 0; i < 10; i++ {
		dir := filepath.Join(root, time.Date(2026, 1, 1+i, 0, 0, 0, 0, time.UTC).Format(backupTimeFormat))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := pruneOldBackups(root, maxBackupsKept); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != maxBackupsKept {
		t.Fatalf("kept %d backups, want %d", len(entries), maxBackupsKept)
	}
}

func TestOfflineDeviceActionReturnsPlainReason(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "pi-lab", "ssh dial failed: connection refused")

	req := httptest.NewRequest("POST", "/api/devices/"+dev.ID+"/api/jobs", strings.NewReader(`{"command":"uname -a"}`))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502; body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ssh dial failed: connection refused") {
		t.Fatalf("response did not include offline reason: %s", rec.Body.String())
	}
}

func TestDevicePolicyEndpoint(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "garage-pi", "offline")

	req := httptest.NewRequest("PATCH", "/api/devices/"+dev.ID+"/policy",
		strings.NewReader(`{"on_disconnect":"stop_after_grace","disconnect_grace_sec":90}`))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	updated, err := tower.fleetSvc.Get(dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.OnDisconnect != fleet.DisconnectStopAfterGrace || updated.DisconnectGraceSec != 90 {
		t.Fatalf("unexpected device policy: %+v", updated)
	}

	badReq := httptest.NewRequest("PATCH", "/api/devices/"+dev.ID+"/policy",
		strings.NewReader(`{"on_disconnect":"bogus","disconnect_grace_sec":30}`))
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid policy status = %d, want 400; body=%s", badRec.Code, badRec.Body.String())
	}
}

func TestReconcilerRestartPolicyAndCrashLoop(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "svc-host", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:          "api-server",
		Kind:          scripts.KindService,
		Command:       "./api",
		Enabled:       true,
		RestartPolicy: scripts.RestartOnFailure,
		DeviceIDs:     []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	// Simulate 4 rapid failures followed by a 5th failure -> crash_loop.
	for i := 0; i < serviceCrashLoopLimit; i++ {
		job, err := tower.agentService.RunJob(dev.ID, "./api", "")
		if err == nil || job != nil {
			t.Fatal("expected RunJob on offline device to fail")
		}
		j, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
		if err != nil {
			t.Fatal(err)
		}
		_ = j
		// Seed a failed job directly via SQLite and feed handleEndedServiceJob.
		failedJob := &jobs.Job{
			ID:         "job-" + string(rune('a'+i)),
			DeviceID:   dev.ID,
			ScriptID:   sc.ID,
			RunKind:    "service",
			Command:    "./api",
			Status:     jobs.JobFailed,
			ExitCode:   1,
			Error:      "exit status 1",
			StartedAt:  now.Add(-2 * time.Second),
			FinishedAt: now,
		}
		target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
		if err != nil {
			t.Fatal(err)
		}
		tower.reconciler.handleEndedServiceJob(now, *sc, *target, failedJob)
	}

	finalTarget, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalTarget.Status != scripts.TargetCrashLoop || finalTarget.DesiredState != scripts.DesiredStopped {
		t.Fatalf("expected crash_loop + stopped after %d failures, got %+v", serviceCrashLoopLimit, finalTarget)
	}
}

func TestSchedulerSkipsOfflineDevice(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "cron-host", "power off")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "nightly-cleanup",
		Kind:      scripts.KindTask,
		Command:   "echo clean",
		Schedule:  "5m",
		Enabled:   true,
		DeviceIDs: []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	tower.scheduler.tick(time.Now().UTC())
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.Status != scripts.TargetSkipped || !strings.Contains(target.LastError, "power off") {
		t.Fatalf("expected skipped target with offline reason, got %+v", target)
	}
}

func TestScriptHandlersCRUDAndStartOfflineFails(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "app-node", "tailscale down")

	body, _ := json.Marshal(saveScriptRequest{
		Name:          "worker",
		Kind:          scripts.KindService,
		Command:       "echo hi",
		RestartPolicy: scripts.RestartAlways,
		DeviceIDs:     []string{dev.ID},
	})
	req := httptest.NewRequest("POST", "/api/scripts", bytes.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("create script status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var created struct {
		Data scripts.Script `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Starting a service on an offline device must fail immediately with 502 + reason.
	startReq := httptest.NewRequest("POST", "/api/scripts/"+created.Data.ID+"/targets/"+dev.ID+"/start", nil)
	startReq.Host = "127.0.0.1:8080"
	startRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusBadGateway {
		t.Fatalf("start offline status = %d, want 502; body=%s", startRec.Code, startRec.Body.String())
	}
	if !strings.Contains(startRec.Body.String(), "tailscale down") {
		t.Fatalf("start offline body missing reason: %s", startRec.Body.String())
	}
}

func TestDisabledServiceAndRestartingState(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "svc-box", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:          "daemon",
		Kind:          scripts.KindService,
		Command:       "sleep 10",
		Enabled:       true,
		RestartPolicy: scripts.RestartAlways,
		DeviceIDs:     []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredRunning, true); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status: scripts.TargetRunning,
	}); err != nil {
		t.Fatal(err)
	}

	// Disabling the service must keep it visible to ListServiceTargets until
	// the reconciler transitions its desired_state/status to stopped.
	disabled, err := tower.scriptStore.Update(sc.ID, scripts.SaveInput{
		Name:          "daemon",
		Kind:          scripts.KindService,
		Command:       "sleep 10",
		Enabled:       false,
		RestartPolicy: scripts.RestartAlways,
		DeviceIDs:     []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := tower.scriptStore.ListServiceTargets()
	if err != nil || len(items) != 1 {
		t.Fatalf("expected disabled active service in ListServiceTargets, got %d (%v)", len(items), err)
	}
	tower.reconciler.reconcileTarget(time.Now().UTC(), *disabled, items[0].Target)

	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.DesiredState != scripts.DesiredStopped || target.Status != scripts.TargetStopped {
		t.Fatalf("expected disabled service to reconcile to stopped, got %+v", target)
	}

	// Starting a disabled service must fail immediately with 400.
	startReq := httptest.NewRequest("POST", "/api/scripts/"+sc.ID+"/targets/"+dev.ID+"/start", nil)
	startReq.Host = "127.0.0.1:8080"
	startRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusBadRequest {
		t.Fatalf("start disabled status = %d, want 400; body=%s", startRec.Code, startRec.Body.String())
	}
}

func TestReconcilerRestartingWaitsForOldJob(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "restart-box", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:          "web",
		Kind:          scripts.KindService,
		Command:       "sleep 10",
		Enabled:       true,
		RestartPolicy: scripts.RestartAlways,
		DeviceIDs:     []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed an active job in agent_jobs and put the target in TargetRestarting
	// before connecting the stream so background reconciler ticks cannot race.
	oldJob, err := tower.agentService.Jobs().CreateRun(dev.ID, "sleep 10", "", sc.ID, "service", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.agentService.Jobs().MarkRunning(oldJob.ID); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:       scripts.TargetRestarting,
		CurrentJobID: &oldJob.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredRunning, true); err != nil {
		t.Fatal(err)
	}

	addr := fmt.Sprintf("127.0.0.1:%d", tower.cfg.Master.AgentGRPCPort)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	streamCtx, cancelStream := context.WithCancel(context.Background())
	defer cancelStream()
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: "reg-1",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "restart-box",
				Hostname:  "restart-box",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
				Jobs:      []*agentv1.JobState{{Id: oldJob.ID, Detached: true}},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	regMsg, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if regMsg.GetRegisterResponse().GetDeviceId() != dev.ID {
		t.Fatalf("unexpected device ID: %q", regMsg.GetRegisterResponse().GetDeviceId())
	}

	// On connect, reconciler sees TargetRestarting + oldJob running -> sends
	// CancelRequest and waits without launching a second RunJob.
	cancelMsg, err := stream.Recv()
	if err != nil || cancelMsg.GetCancel() == nil || cancelMsg.RequestId != oldJob.ID {
		t.Fatalf("expected CancelRequest for %s, got %+v (%v)", oldJob.ID, cancelMsg, err)
	}
	afterWait, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterWait.Status != scripts.TargetRestarting || afterWait.CurrentJobID != oldJob.ID {
		t.Fatalf("expected target to stay restarting on %s, got %+v", oldJob.ID, afterWait)
	}

	// Once the old job reaches a terminal state, reconciler launches the
	// replacement job and transitions to TargetRunning.
	if err := tower.agentService.Jobs().Finish(oldJob.ID, 0, "", true); err != nil {
		t.Fatal(err)
	}
	tower.reconciler.reconcile(time.Now().UTC())
	afterLaunch, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterLaunch.Status != scripts.TargetRunning || afterLaunch.CurrentJobID == "" || afterLaunch.CurrentJobID == oldJob.ID {
		t.Fatalf("expected replacement job running, got %+v", afterLaunch)
	}
	runMsg, err := stream.Recv()
	if err != nil || runMsg.GetRunJob() == nil || runMsg.RequestId != afterLaunch.CurrentJobID {
		t.Fatalf("expected RunJob for replacement %s, got %+v (%v)", afterLaunch.CurrentJobID, runMsg, err)
	}
}
