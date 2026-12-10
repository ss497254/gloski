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
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/scripts"
	"github.com/ss497254/gloski/proto/agentv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func seedOfflineDevice(t *testing.T, tower *Tower, name, reason string) *fleet.Device {
	t.Helper()
	resp, err := tower.registry.Register(fleet.RegisterRequest{
		JoinToken: tower.JoinToken(),
		Name:      name,
		Hostname:  name,
		Platform:  "linux/amd64",
		Version:   "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.registry.SetOffline(resp.DeviceID, reason, time.Now().UTC().Add(-2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	dev, err := tower.registry.Get(resp.DeviceID)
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
		job, err := tower.agentService.RunJob(context.Background(), dev.ID, "./api", "")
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

func TestScriptHandlersCRUDAndStartOfflineSetsDesiredState(t *testing.T) {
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

	// Starting a service on an offline device records the desired state
	// instead of failing; the reconciler launches it on reconnect.
	startReq := httptest.NewRequest("POST", "/api/scripts/"+created.Data.ID+"/targets/"+dev.ID+"/start", nil)
	startReq.Host = "127.0.0.1:8080"
	startRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusOK {
		t.Fatalf("start offline status = %d, want 200; body=%s", startRec.Code, startRec.Body.String())
	}
	target, err := tower.scriptStore.GetTarget(created.Data.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.DesiredState != scripts.DesiredRunning {
		t.Fatalf("start offline desired_state = %q, want running; body=%s", target.DesiredState, startRec.Body.String())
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
	tower.reconciler.reconcileTarget(time.Now().UTC(), *disabled, items[0].Target, nil)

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

func TestReconcilerMissingJobDoesNotLaunchDuplicateService(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "missing-job", "offline")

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
	// A live stream is needed: the reconciler leaves disconnected devices alone.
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
		RequestId: "reg-missing-job",
		Payload: &agentv1.AgentMessage_Register{Register: &agentv1.RegisterRequest{
			JoinToken: tower.JoinToken(),
			Name:      "missing-job",
			Hostname:  "missing-job",
			Platform:  "linux/amd64",
			Version:   "test",
			Protocol:  agentv1.ProtocolVersion,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}

	job, err := tower.agentService.Jobs().CreateRun(dev.ID, "sleep 10", "", sc.ID, "service")
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &job.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredRunning, true); err != nil {
		t.Fatal(err)
	}
	if err := tower.agentService.Jobs().Delete(job.ID); err != nil {
		t.Fatal(err)
	}

	target := scripts.Target{ScriptID: sc.ID, DeviceID: dev.ID, DesiredState: scripts.DesiredRunning, Status: scripts.TargetRunning, CurrentJobID: job.ID}
	tower.reconciler.reconcileTarget(time.Now().UTC(), *sc, target, nil)

	after, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != scripts.TargetRunning || after.CurrentJobID != job.ID {
		t.Fatalf("missing job caused a second service: %+v", after)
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
	oldJob, err := tower.agentService.Jobs().CreateRun(dev.ID, "sleep 10", "", sc.ID, "service")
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
				Jobs:      []*agentv1.JobState{{Id: oldJob.ID}},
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

// Starting a service on an offline device records the desired state instead
// of failing: the reconciler launches it when the agent reconnects.
func TestStartServiceWhileOfflineSetsDesiredState(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "offline-start", "offline")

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
	failures := 3
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:              scripts.TargetCrashLoop,
		ConsecutiveFailures: &failures,
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "/api/scripts/"+sc.ID+"/targets/"+dev.ID+"/start", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("start offline status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.DesiredState != scripts.DesiredRunning || target.Status != scripts.TargetIdle || target.ConsecutiveFailures != 0 {
		t.Fatalf("offline start did not record clean desired state: %+v", target)
	}

	// When the agent reconnects, the reconciler launches the service.
	addr := fmt.Sprintf("127.0.0.1:%d", tower.cfg.Master.AgentGRPCPort)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	streamCtx, cancelStream := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStream()
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: "reg-offline-start",
		Payload: &agentv1.AgentMessage_Register{Register: &agentv1.RegisterRequest{
			JoinToken: tower.JoinToken(),
			Name:      "offline-start",
			Hostname:  "offline-start",
			Platform:  "linux/amd64",
			Version:   "test",
			Protocol:  agentv1.ProtocolVersion,
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}
	runMsg, err := stream.Recv()
	if err != nil || runMsg.GetRunJob() == nil {
		t.Fatalf("expected RunJob after reconnect, got %+v (%v)", runMsg, err)
	}
}

// Restarting a service on an offline device with an active job parks the
// target in restarting; the reconciler cancels and relaunches on reconnect
// (covered by TestReconcilerRestartingWaitsForOldJob).
func TestRestartServiceWhileOfflineWaitsInRestarting(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "offline-restart", "offline")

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
	oldJob, err := tower.agentService.Jobs().CreateRun(dev.ID, "sleep 10", "", sc.ID, "service")
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.agentService.Jobs().MarkRunning(oldJob.ID); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &oldJob.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.SetTargetDesiredState(sc.ID, dev.ID, scripts.DesiredRunning, false); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest("POST", "/api/scripts/"+sc.ID+"/targets/"+dev.ID+"/restart", nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("restart offline status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.DesiredState != scripts.DesiredRunning || target.Status != scripts.TargetRestarting || target.CurrentJobID != oldJob.ID {
		t.Fatalf("offline restart did not park in restarting on the old job: %+v", target)
	}
}

// A service whose agent exited (it lost the master, or was replaced) comes
// back by itself when the agent reconnects without it, even with restart
// policy "never": the service did not exit, its agent did.
func TestServiceRestartsAfterItsAgentExited(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "revive-box", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:          "web",
		Kind:          scripts.KindService,
		Command:       "sleep 100",
		Enabled:       true,
		RestartPolicy: scripts.RestartNever,
		DeviceIDs:     []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	oldJob, err := tower.agentService.Jobs().CreateRun(dev.ID, "sleep 100", "", sc.ID, "service")
	if err != nil {
		t.Fatal(err)
	}
	if err := tower.agentService.Jobs().MarkRunning(oldJob.ID); err != nil {
		t.Fatal(err)
	}
	if err := tower.scriptStore.UpdateTargetRuntime(sc.ID, dev.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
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
	streamCtx, cancelStream := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelStream()
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	// The new agent holds no jobs: the old one stopped them when it exited.
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: "reg-1",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "revive-box",
				Hostname:  "revive-box",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	regMsg, err := stream.Recv()
	if err != nil {
		t.Fatal(err)
	}
	if got := regMsg.GetRegisterResponse().GetMasterGraceSec(); got != int32(agentstream.DefaultMasterGrace/time.Second) {
		t.Fatalf("registration reply grace = %d, want the default", got)
	}

	var runMsg *agentv1.MasterMessage
	for runMsg == nil {
		msg, err := stream.Recv()
		if err != nil {
			t.Fatalf("no RunJob for the service after reconnect: %v", err)
		}
		if msg.GetRunJob() != nil {
			runMsg = msg
		}
	}
	abandoned, err := tower.agentService.GetJob(oldJob.ID)
	if err != nil {
		t.Fatal(err)
	}
	if abandoned.Status != jobs.JobAbandoned || abandoned.Error == "" {
		t.Fatalf("old job = %s %q, want abandoned with a reason", abandoned.Status, abandoned.Error)
	}
	// The RunJob goes out before the target row records the new job.
	var target *scripts.Target
	for deadline := time.Now().Add(3 * time.Second); ; {
		target, err = tower.scriptStore.GetTarget(sc.ID, dev.ID)
		if err != nil {
			t.Fatal(err)
		}
		if target.CurrentJobID == runMsg.RequestId || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if target.Status != scripts.TargetRunning || target.DesiredState != scripts.DesiredRunning ||
		target.CurrentJobID != runMsg.RequestId || target.ConsecutiveFailures != 0 {
		t.Fatalf("service target after revive = %+v, want running on job %s", target, runMsg.RequestId)
	}
}

func TestUpdateScriptCancelsRemovedTargetAndGuardsStaleJobFinish(t *testing.T) {
	tower := newRoutesTower(t)
	dev1 := seedOfflineDevice(t, tower, "node-1", "offline")
	dev2 := seedOfflineDevice(t, tower, "node-2", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "svc",
		Kind:      scripts.KindService,
		Command:   "sleep 30",
		Enabled:   true,
		DeviceIDs: []string{dev1.ID, dev2.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	job2, err := tower.agentService.Jobs().CreateRun(dev2.ID, "sleep 30", "", sc.ID, "service")
	if err != nil {
		t.Fatal(err)
	}
	_ = tower.agentService.Jobs().MarkRunning(job2.ID)
	_ = tower.scriptStore.UpdateTargetRuntime(sc.ID, dev2.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &job2.ID,
	})

	// Removing dev2 from device_ids while dev2 is offline must mark job2 stopped
	// so reconcileJobs stops it on reconnect.
	body, _ := json.Marshal(saveScriptRequest{
		Name:      "svc",
		Kind:      scripts.KindService,
		Command:   "sleep 30",
		DeviceIDs: []string{dev1.ID},
	})
	req := httptest.NewRequest("PATCH", "/api/scripts/"+sc.ID, bytes.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, body=%s", rec.Code, rec.Body.String())
	}
	afterJob2, err := tower.agentService.GetJob(job2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterJob2.Status != jobs.JobStopped {
		t.Fatalf("removed target job status = %s, want stopped", afterJob2.Status)
	}

	// Stale non-service job finish must not clobber a newer running job on the target.
	task, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "task",
		Kind:      scripts.KindTask,
		Command:   "echo ok",
		Enabled:   true,
		DeviceIDs: []string{dev1.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	oldTaskJob, _ := tower.agentService.Jobs().CreateRun(dev1.ID, "echo ok", "", task.ID, "task")
	newTaskJob, _ := tower.agentService.Jobs().CreateRun(dev1.ID, "echo ok", "", task.ID, "task")
	_ = tower.agentService.Jobs().Finish(oldTaskJob.ID, 0, "", false)
	_ = tower.scriptStore.UpdateTargetRuntime(task.ID, dev1.ID, scripts.TargetPatch{
		Status:       scripts.TargetRunning,
		CurrentJobID: &newTaskJob.ID,
	})
	tower.reconciler.handleJobFinish(oldTaskJob.ID)
	t1, _ := tower.scriptStore.GetTarget(task.ID, dev1.ID)
	if t1.Status != scripts.TargetRunning || t1.CurrentJobID != newTaskJob.ID {
		t.Fatalf("stale job finish clobbered target: %+v", t1)
	}
}

func TestTargetOverrideEndpointAndPaginatedJobLogs(t *testing.T) {
	tower := newRoutesTower(t)
	dev := seedOfflineDevice(t, tower, "log-node", "offline")

	sc, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "multi-host",
		Kind:      scripts.KindTask,
		Command:   "echo base",
		CWD:       "/opt/base",
		DeviceIDs: []string{dev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// PATCH /api/scripts/{id}/targets/{deviceId} sets per-device override.
	ovReq := httptest.NewRequest("PATCH", "/api/scripts/"+sc.ID+"/targets/"+dev.ID,
		strings.NewReader(`{"command_override":"echo override","cwd_override":"/srv/custom"}`))
	ovReq.Host = "127.0.0.1:8080"
	ovReq.Header.Set("Content-Type", "application/json")
	ovRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(ovRec, ovReq)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("update target status = %d, body=%s", ovRec.Code, ovRec.Body.String())
	}
	target, err := tower.scriptStore.GetTarget(sc.ID, dev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if target.CommandOverride != "echo override" || target.CWDOverride != "/srv/custom" {
		t.Fatalf("unexpected target overrides: %+v", target)
	}

	// Connect an agent stream so POST /api/scripts/{id}/run accepts custom command/cwd.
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
		RequestId: "reg-ov",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "log-node",
				Hostname:  "log-node",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}

	runReq := httptest.NewRequest("POST", "/api/scripts/"+sc.ID+"/run",
		strings.NewReader(fmt.Sprintf(`{"device_ids":[%q],"command":"echo adhoc-override","cwd":"/tmp"}`, dev.ID)))
	runReq.Host = "127.0.0.1:8080"
	runReq.Header.Set("Content-Type", "application/json")
	runRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(runRec, runReq)
	if runRec.Code != http.StatusOK {
		t.Fatalf("run script status = %d, body=%s", runRec.Code, runRec.Body.String())
	}
	msg, err := stream.Recv()
	if err != nil || msg.GetRunJob().GetCommand() != "echo adhoc-override" || msg.GetRunJob().GetCwd() != "/tmp" {
		t.Fatalf("unexpected RunJob payload: %+v (%v)", msg, err)
	}

	// Seed multi-KB job output and test tail/before/after HTTP pagination.
	job, err := tower.agentService.Jobs().CreateRun(dev.ID, "echo lines", "", "", "adhoc")
	if err != nil {
		t.Fatal(err)
	}
	_ = tower.agentService.Jobs().MarkRunning(job.ID)
	for i := 1; i <= 60; i++ {
		line := fmt.Sprintf("line-%02d-%s\n", i, strings.Repeat("a", 40))
		if _, err := tower.agentService.Jobs().AppendLogDelta(job.ID, uint64(i), []byte(line), false); err != nil {
			t.Fatal(err)
		}
	}

	getPage := func(query string) jobs.LogPage {
		req := httptest.NewRequest("GET", "/api/devices/"+dev.ID+"/api/jobs/"+job.ID+"/logs"+query, nil)
		req.Host = "127.0.0.1:8080"
		rec := httptest.NewRecorder()
		tower.Router().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET logs%s status = %d, body=%s", query, rec.Code, rec.Body.String())
		}
		var page jobs.LogPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}

	tail := getPage("?limit=1024")
	if !tail.HasMoreBefore || tail.HasMoreAfter || tail.EndOffset != tail.TotalBytes {
		t.Fatalf("unexpected tail page: %+v", tail)
	}
	before := getPage(fmt.Sprintf("?mode=before&offset=%d&limit=1024", tail.StartOffset))
	if before.EndOffset != tail.StartOffset {
		t.Fatalf("before end_offset = %d, want %d", before.EndOffset, tail.StartOffset)
	}
	after := getPage(fmt.Sprintf("?mode=after&offset=%d&limit=1024", before.StartOffset))
	if after.StartOffset != before.StartOffset || !strings.HasPrefix(after.Text, strings.Split(before.Text, "\n")[0]) {
		t.Fatalf("unexpected after page: %+v", after)
	}
}

func TestFleetWSSendsStatsAndScriptsOnlyWhenSubscribed(t *testing.T) {
	tower := newRoutesTower(t)

	// Connect an agent over gRPC so heartbeats flow into Tower.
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
		RequestId: "reg-ws",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "ws-node",
				Hostname:  "ws-node",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(tower.Router())
	defer srv.Close()
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/fleet/ws"
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Origin": {srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	events := make(chan fleet.Event, 16)
	go func() {
		for {
			var ev fleet.Event
			if err := ws.ReadJSON(&ev); err != nil {
				return
			}
			events <- ev
		}
	}()

	select {
	case snap := <-events:
		if snap.Type != "snapshot" {
			t.Fatalf("first event = %+v, want snapshot", snap)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for snapshot")
	}

	// Send a heartbeat with stats and create a script while client has NO topic subscriptions.
	if err := stream.Send(&agentv1.AgentMessage{
		Payload: &agentv1.AgentMessage_Heartbeat{
			Heartbeat: &agentv1.Heartbeat{
				StatsJson: `{"hostname":"ws-node","cpu":{"cores":2,"usage_percent":25},"memory":{"total":1024,"used":256,"used_percent":25}}`,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(saveScriptRequest{
		Name:    "ws-task",
		Kind:    scripts.KindTask,
		Command: "echo hi",
	})
	createReq := httptest.NewRequest("POST", "/api/scripts", bytes.NewReader(body))
	createReq.Host = "127.0.0.1:8080"
	createReq.Header.Set("Content-Type", "application/json")
	createRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(createRec, createReq)
	if createRec.Code != http.StatusOK {
		t.Fatalf("create script status = %d", createRec.Code)
	}

	// Unsubscribed client must NOT receive devices, device.stats, or script.updated.
	select {
	case unexpected := <-events:
		t.Fatalf("expected no WS frames while unsubscribed, got %+v", unexpected)
	case <-time.After(200 * time.Millisecond):
	}

	// Subscribe to fleet:stats and scripts; client immediately gets cached device.stats
	// and master tells the connected agent to stream stats every 5s (fleet-wide
	// cadence; per-device subscribers still get 2s).
	if err := ws.WriteJSON(map[string]any{
		"action": "subscribe",
		"topics": []string{"fleet:stats", "scripts"},
	}); err != nil {
		t.Fatal(err)
	}
	ctrlMsg, err := stream.Recv()
	if err != nil || ctrlMsg.GetStatsStream() == nil || ctrlMsg.GetStatsStream().GetIntervalSec() != 5 {
		t.Fatalf("expected StatsStreamControl(5) on subscribe, got %+v (%v)", ctrlMsg, err)
	}
	select {
	case cachedStats := <-events:
		if cachedStats.Type != "device.stats" {
			t.Fatalf("expected initial cached device.stats after subscribing to fleet:stats, got %+v", cachedStats)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for cached device.stats on subscribe")
	}

	// Next heartbeat and script update now arrive over WS.
	if err := stream.Send(&agentv1.AgentMessage{
		Payload: &agentv1.AgentMessage_Heartbeat{
			Heartbeat: &agentv1.Heartbeat{
				StatsJson: `{"hostname":"ws-node","cpu":{"cores":2,"usage_percent":55},"memory":{"total":1024,"used":512,"used_percent":50}}`,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case liveStats := <-events:
		if liveStats.Type != "device.stats" || liveStats.Stats == nil || liveStats.Stats.CPU.UsagePercent != 55 {
			t.Fatalf("expected live device.stats 55%%, got %+v", liveStats)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for live device.stats")
	}

	// Unsubscribing restores interval 0 (default idle heartbeat cadence).
	if err := ws.WriteJSON(map[string]any{
		"action": "unsubscribe",
		"topics": []string{"fleet:stats"},
	}); err != nil {
		t.Fatal(err)
	}
	stopCtrl, err := stream.Recv()
	if err != nil || stopCtrl.GetStatsStream() == nil || stopCtrl.GetStatsStream().GetIntervalSec() != 0 {
		t.Fatalf("expected StatsStreamControl(0) on unsubscribe, got %+v (%v)", stopCtrl, err)
	}
}

func TestSchedulerOverlapAndExclusiveGuards(t *testing.T) {
	tower := newRoutesTower(t)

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
		RequestId: "reg-excl",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "excl-node",
				Hostname:  "excl-node",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	regResp, err := stream.Recv()
	if err != nil || regResp.GetRegisterResponse() == nil {
		t.Fatalf("expected RegisterResponse, got %+v (%v)", regResp, err)
	}
	deviceID := regResp.GetRegisterResponse().GetDeviceId()

	schedScript, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:       "excl-cron",
		Kind:       scripts.KindTask,
		Command:    "echo $GLOSKI_PARAM_ITEM",
		Schedule:   "1m",
		Enabled:    true,
		TimeoutSec: 30,
		Exclusive:  true,
		Params: []scripts.ScriptParam{
			{Name: "ITEM", Default: "ok", Required: true},
		},
		DeviceIDs: []string{deviceID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// First tick launches the job.
	now := time.Now().UTC()
	tower.scheduler.tick(now)
	msg, err := stream.Recv()
	if err != nil || msg.GetRunJob() == nil {
		t.Fatalf("expected RunJob on first tick, got %+v (%v)", msg, err)
	}
	if msg.GetRunJob().GetTimeoutSec() != 30 || msg.GetRunJob().GetEnv()["GLOSKI_PARAM_ITEM"] != "ok" {
		t.Fatalf("unexpected RunJob payload: %+v", msg.GetRunJob())
	}
	firstJobID := msg.GetRequestId()

	// Second tick while first job is still running must not launch an overlapping job.
	tower.scheduler.tick(now.Add(2 * time.Minute))
	targetAfterOverlap, _ := tower.scriptStore.GetTarget(schedScript.ID, deviceID)
	if targetAfterOverlap.CurrentJobID != firstJobID || targetAfterOverlap.Status != scripts.TargetRunning {
		t.Fatalf("overlap guard failed: %+v", targetAfterOverlap)
	}

	// Another script run on the same device must be skipped while exclusive script is active.
	otherScript, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "normal-task",
		Kind:      scripts.KindTask,
		Command:   "echo $GLOSKI_PARAM_TARGET",
		Enabled:   true,
		Params:    []scripts.ScriptParam{{Name: "TARGET", Required: true}},
		DeviceIDs: []string{deviceID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Missing required param returns 400.
	badReq := httptest.NewRequest("POST", "/api/scripts/"+otherScript.ID+"/run", strings.NewReader(`{}`))
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing required param, got %d (%s)", badRec.Code, badRec.Body.String())
	}

	// With param while exclusive job is still running -> skipped result.
	skipReq := httptest.NewRequest("POST", "/api/scripts/"+otherScript.ID+"/run", strings.NewReader(`{"params":{"TARGET":"disk"}}`))
	skipReq.Host = "127.0.0.1:8080"
	skipReq.Header.Set("Content-Type", "application/json")
	skipRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(skipRec, skipReq)
	if skipRec.Code != http.StatusOK || !strings.Contains(skipRec.Body.String(), `"status":"skipped"`) {
		t.Fatalf("expected skipped due to exclusive script, got %d (%s)", skipRec.Code, skipRec.Body.String())
	}
}

func TestConcurrentExclusiveScriptRunsAreSerialized(t *testing.T) {
	tower := newRoutesTower(t)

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
		RequestId: "reg-conc",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "conc-node",
				Hostname:  "conc-node",
				Platform:  "linux/amd64",
				Version:   "test",
				Protocol:  agentv1.ProtocolVersion,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	regResp, err := stream.Recv()
	if err != nil || regResp.GetRegisterResponse() == nil {
		t.Fatalf("expected RegisterResponse, got %+v (%v)", regResp, err)
	}
	deviceID := regResp.GetRegisterResponse().GetDeviceId()

	excl, err := tower.scriptStore.Create(scripts.SaveInput{
		Name:      "conc-excl",
		Kind:      scripts.KindTask,
		Command:   "sleep 5",
		Enabled:   true,
		Exclusive: true,
		DeviceIDs: []string{deviceID},
	})
	if err != nil {
		t.Fatal(err)
	}

	const n = 4
	bodies := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest("POST", "/api/scripts/"+excl.ID+"/run", nil)
			req.Host = "127.0.0.1:8080"
			rec := httptest.NewRecorder()
			tower.Router().ServeHTTP(rec, req)
			bodies[idx] = rec.Body.String()
		}(i)
	}
	close(start)
	wg.Wait()

	runningCount, skippedCount := 0, 0
	for _, b := range bodies {
		if strings.Contains(b, `"status":"running"`) {
			runningCount++
		} else if strings.Contains(b, `"status":"skipped"`) {
			skippedCount++
		}
	}
	if runningCount != 1 || skippedCount != n-1 {
		t.Fatalf("expected 1 running and %d skipped, got running=%d skipped=%d bodies=%v", n-1, runningCount, skippedCount, bodies)
	}
}
