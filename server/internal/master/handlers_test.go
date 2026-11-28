package master

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/provisioning/sshtest"
	"github.com/ss497254/gloski/proto/agentv1"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func seedKnownHost(t *testing.T, knownHostsPath, host string, port int) {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(host, strconv.Itoa(port)))}, sshPub)
	f, err := os.OpenFile(knownHostsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

func TestWaitDisconnectAndForgetUnusedKnownHost(t *testing.T) {
	tower := newRoutesTower(t)

	// Disconnected device returns immediately.
	if !tower.agentService.WaitDisconnect("missing-device", 50*time.Millisecond) {
		t.Fatal("expected WaitDisconnect to return true for disconnected device")
	}

	addr := fmt.Sprintf("127.0.0.1:%d", tower.cfg.Master.AgentGRPCPort)
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	streamCtx, cancelStream := context.WithCancel(context.Background())
	stream, err := agentv1.NewAgentClient(conn).Connect(streamCtx)
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&agentv1.AgentMessage{
		RequestId: "reg-del-1",
		Payload: &agentv1.AgentMessage_Register{
			Register: &agentv1.RegisterRequest{
				JoinToken: tower.JoinToken(),
				Name:      "del-online",
				Hostname:  "del-online",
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

	// Stream still open -> WaitDisconnect times out.
	if tower.agentService.WaitDisconnect(deviceID, 40*time.Millisecond) {
		t.Fatal("expected WaitDisconnect to return false while stream is open")
	}

	// Create two deployments sharing 10.0.0.5:22 and one on 10.0.0.6:2222.
	now := time.Now().UTC()
	dep1 := &fleet.Deployment{
		ID: "dep-shared-1", Name: "del-online", Host: "10.0.0.5", User: "root",
		SSHPort: 22, AgentPort: 18081, MasterURL: "http://127.0.0.1:9090",
		DeviceID: deviceID, Status: fleet.DeployRunning, CreatedAt: now, UpdatedAt: now,
	}
	dep2 := &fleet.Deployment{
		ID: "dep-shared-2", Name: "other-box", Host: "10.0.0.5", User: "root",
		SSHPort: 22, AgentPort: 18081, MasterURL: "http://127.0.0.1:9090",
		Status: fleet.DeployRunning, CreatedAt: now, UpdatedAt: now,
	}
	dep3 := &fleet.Deployment{
		ID: "dep-solo", Name: "solo-box", Host: "10.0.0.6", User: "root",
		SSHPort: 2222, AgentPort: 18081, MasterURL: "http://127.0.0.1:9090",
		Status: fleet.DeployRunning, CreatedAt: now, UpdatedAt: now,
	}
	for _, dep := range []*fleet.Deployment{dep1, dep2, dep3} {
		if err := tower.fleetSvc.CreateDeployment(dep); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tower.db.DB().Exec(`UPDATE devices SET deploy_id = ? WHERE id = ?`, dep1.ID, deviceID); err != nil {
		t.Fatal(err)
	}

	knownHostsPath := tower.installer.KnownHosts
	seedKnownHost(t, knownHostsPath, "10.0.0.5", 22)
	seedKnownHost(t, knownHostsPath, "10.0.0.6", 2222)

	// Deleting dep1 leaves dep2 using 10.0.0.5:22, so known_hosts must retain 10.0.0.5.
	go func() {
		msg, recvErr := stream.Recv()
		if recvErr == nil && msg.GetShutdown() != nil && msg.GetShutdown().GetUninstall() {
			cancelStream()
		}
	}()

	req := httptest.NewRequest(http.MethodDelete, "/api/devices/"+deviceID, nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/devices/%s status = %d (%s)", deviceID, rec.Code, rec.Body.String())
	}

	data, err := os.ReadFile(knownHostsPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "10.0.0.5") {
		t.Fatalf("expected shared host 10.0.0.5 to remain in known_hosts, got %q", string(data))
	}

	// Forgetting unused 10.0.0.6:2222 removes it cleanly.
	tower.fleetAPI.forgetDeviceHostIfUnused("10.0.0.6", 2222, dep3.ID)
	data, err = os.ReadFile(knownHostsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "10.0.0.6") {
		t.Fatalf("expected unused host 10.0.0.6 to be removed from known_hosts, got %q", string(data))
	}
}

func TestDeleteOfflineDeviceTriggersSSHUninstallAndForgetsHost(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uninstall script supports Linux only")
	}
	tower := newRoutesTower(t)

	sshSrv, err := sshtest.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer sshSrv.Close()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "id_ed25519")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	tower.installer = provisioning.NewInstaller(tower.dist, keyFile, filepath.Join(tower.cfg.DataDir, "known_hosts"))
	tower.fleetAPI.installer = tower.installer

	// Seed an offline device whose deployment points to the test SSH server.
	dev := seedOfflineDevice(t, tower, "offline-ssh-box", "unreachable")
	host, portText, _ := net.SplitHostPort(sshSrv.Addr())
	sshPort, _ := strconv.Atoi(portText)
	now := time.Now().UTC()
	dep := &fleet.Deployment{
		ID: "dep-offline-ssh", Name: dev.Name, Host: host, User: "tester",
		SSHPort: sshPort, AgentPort: 18081, MasterURL: "http://127.0.0.1:9090",
		DeviceID: dev.ID, Status: fleet.DeployFailed, CreatedAt: now, UpdatedAt: now,
	}
	if err := tower.fleetSvc.CreateDeployment(dep); err != nil {
		t.Fatal(err)
	}
	if _, err := tower.db.DB().Exec(`UPDATE devices SET deploy_id = ? WHERE id = ?`, dep.ID, dev.ID); err != nil {
		t.Fatal(err)
	}
	seedKnownHost(t, tower.installer.KnownHosts, host, sshPort)

	// Create a fake /tmp/gloski marker? No, leave /tmp untouched: Remove runs
	// UninstallScript(/tmp/gloski) safely when nothing is there and removes known_hosts.
	req := httptest.NewRequest(http.MethodDelete, "/api/devices/"+dev.ID, nil)
	req.Host = "127.0.0.1:8080"
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE status = %d (%s)", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(tower.installer.KnownHosts)
		if err == nil && !strings.Contains(string(data), strconv.Itoa(sshPort)) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	data, _ := os.ReadFile(tower.installer.KnownHosts)
	t.Fatalf("expected SSH delete cleanup to remove host:%d from known_hosts, got %q", sshPort, string(data))
}
