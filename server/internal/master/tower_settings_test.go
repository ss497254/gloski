package master

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/observability"
)

func TestTowerSettingsPersistAndApplyLive(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	cfg.Master.LocalAgent = false
	cfg.Master.AgentGRPCPort = freePort(t)

	tower, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tower.Close()
		}
	}()
	defer logger.SetLevel(logger.ParseLevel(cfg.LogLevel))
	defer observability.Set(observability.Full)

	body := []byte(`{"log_level":"debug","observability_level":"normal","device_timeout":75,"deploy_timeout":180,"agent_grpc_url":"http://10.0.0.4:9090/","agent_grace":120}`)
	req := httptest.NewRequest("PATCH", "/api/tower/settings", bytes.NewReader(body))
	req.Host = "127.0.0.1:8080"
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	tower.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/tower/settings status = %d, body = %s", rec.Code, rec.Body.String())
	}

	var env struct {
		Data struct {
			LogLevel              string `json:"log_level"`
			Observability         string `json:"observability_level"`
			DeviceTimeout         int    `json:"device_timeout"`
			DeployTimeout         int    `json:"deploy_timeout"`
			AgentGRPCURL          string `json:"agent_grpc_url"`
			AgentGRPCURLEffective string `json:"agent_grpc_url_effective"`
			AgentGrace            int    `json:"agent_grace"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.LogLevel != "debug" || env.Data.DeviceTimeout != 75 || env.Data.DeployTimeout != 180 {
		t.Fatalf("unexpected settings response: %+v", env.Data)
	}
	if env.Data.AgentGRPCURL != "http://10.0.0.4:9090" {
		t.Fatalf("agent_grpc_url = %q, want the trailing slash trimmed", env.Data.AgentGRPCURL)
	}
	if env.Data.AgentGRPCURLEffective != "http://10.0.0.4:9090" {
		t.Fatalf("agent_grpc_url_effective = %q", env.Data.AgentGRPCURLEffective)
	}
	if env.Data.AgentGrace != 120 || tower.agentService.MasterGrace() != 120 {
		t.Fatalf("agent_grace = %d (live %d), want 120", env.Data.AgentGrace, tower.agentService.MasterGrace())
	}

	// A grace shorter than a master restart would kill agents during one.
	badGrace := httptest.NewRequest("PATCH", "/api/tower/settings", strings.NewReader(`{"agent_grace":10}`))
	badGrace.Host = "127.0.0.1:8080"
	badGrace.Header.Set("Content-Type", "application/json")
	badGraceRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badGraceRec, badGrace)
	if badGraceRec.Code != http.StatusBadRequest {
		t.Fatalf("agent_grace=10 status = %d, want 400", badGraceRec.Code)
	}
	if got := tower.agentService.MasterGrace(); got != 120 {
		t.Fatalf("grace after rejected PATCH = %d, want 120", got)
	}

	// Reject out-of-range values cleanly without partial updates.
	badReq := httptest.NewRequest("PATCH", "/api/tower/settings", strings.NewReader(`{"log_level":"error","device_timeout":1}`))
	badReq.Host = "127.0.0.1:8080"
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid device_timeout status = %d, want 400", badRec.Code)
	}
	if logger.LevelString() != "debug" {
		t.Fatalf("log_level mutated on failed PATCH: got %s, want debug", logger.LevelString())
	}

	// A bad agent URL is refused and the previous address stays in effect.
	badURL := httptest.NewRequest("PATCH", "/api/tower/settings", strings.NewReader(`{"agent_grpc_url":"not-a-url"}`))
	badURL.Host = "127.0.0.1:8080"
	badURL.Header.Set("Content-Type", "application/json")
	badURLRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(badURLRec, badURL)
	if badURLRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid agent_grpc_url status = %d, want 400", badURLRec.Code)
	}
	if got := tower.currentAgentGRPCURL(); got != "http://10.0.0.4:9090" {
		t.Fatalf("agent URL after rejected PATCH = %q", got)
	}

	// Trigger maintenance & backup endpoint.
	maintReq := httptest.NewRequest("POST", "/api/tower/maintenance", nil)
	maintReq.Host = "127.0.0.1:8080"
	maintRec := httptest.NewRecorder()
	tower.Router().ServeHTTP(maintRec, maintReq)
	if maintRec.Code != http.StatusOK {
		t.Fatalf("POST /api/tower/maintenance status = %d, body = %s", maintRec.Code, maintRec.Body.String())
	}

	// Reopen against the same data dir and verify persisted settings reload.
	_ = tower.Close()
	closed = true
	logger.SetLevel(logger.ParseLevel("info"))
	cfg.Master.AgentGRPCPort = freePort(t)

	reopened, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	infoReq := httptest.NewRequest("GET", "/api/tower/info", nil)
	infoReq.Host = "127.0.0.1:8080"
	infoRec := httptest.NewRecorder()
	reopened.Router().ServeHTTP(infoRec, infoReq)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("GET /api/tower/info status = %d", infoRec.Code)
	}
	if err := json.Unmarshal(infoRec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.LogLevel != "debug" || env.Data.DeviceTimeout != 75 || env.Data.DeployTimeout != 180 || env.Data.AgentGrace != 120 {
		t.Fatalf("persisted settings not restored on reopen: %+v", env.Data)
	}
}

func patchSettings(t *testing.T, tower *Tower, body, origin string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest("PATCH", "/api/tower/settings", strings.NewReader(body))
	request.Host = "127.0.0.1:8080"
	request.Header.Set("Content-Type", "application/json")
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	response := httptest.NewRecorder()
	tower.Router().ServeHTTP(response, request)
	return response
}

func TestPinnedSettingIsReportedAndRefused(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	port := freePort(t)
	// device_timeout differs from its default, so the file pins it.
	body := fmt.Sprintf(`{"data_dir": %q, "master": {"local_agent": false, "agent_grpc_port": %d, "device_timeout": 60}}`, dir, port)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GLOSKI_MASTER_HEARTBEAT_INTERVAL", "7")
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	tower, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer tower.Close()
	defer observability.Set(observability.Full)

	// A row saved before the setting was pinned must not win over the file.
	if _, err := tower.db.DB().Exec(`INSERT INTO tower_settings (key, value) VALUES ('device_timeout', '300')`); err != nil {
		t.Fatal(err)
	}
	tower.loadTowerSettings()
	if got := tower.registry.DeviceTimeout(); got != 60 {
		t.Fatalf("device_timeout = %d, want the pinned 60", got)
	}

	info := tower.towerInfoPayload()
	pinned, _ := info["pinned"].(map[string]string)
	if pinned["device_timeout"] != path || pinned["heartbeat_interval"] != "GLOSKI_MASTER_HEARTBEAT_INTERVAL" {
		t.Fatalf("pinned = %v", pinned)
	}

	response := patchSettings(t, tower, `{"heartbeat_interval": 5}`, "")
	if response.Code != http.StatusBadRequest {
		t.Fatalf("PATCH of a pinned setting status = %d, want 400", response.Code)
	}
	var envelope struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	_ = json.Unmarshal(response.Body.Bytes(), &envelope)
	if envelope.Code != errcode.SettingPinned || !strings.Contains(envelope.Error, "GLOSKI_MASTER_HEARTBEAT_INTERVAL") {
		t.Fatalf("pinned refusal = %+v", envelope)
	}
	if got := tower.registry.HeartbeatInterval(); got != 7 {
		t.Fatalf("heartbeat after refused PATCH = %d, want 7", got)
	}

	// Unpinned settings still save.
	if response := patchSettings(t, tower, `{"deploy_timeout": 200}`, ""); response.Code != http.StatusOK {
		t.Fatalf("PATCH of an unpinned setting = %d %s", response.Code, response.Body.String())
	}
}

func TestNewLiveSettingsPersistAndApply(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	cfg.Master.LocalAgent = false
	cfg.Master.AgentGRPCPort = freePort(t)
	tower, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = tower.Close()
		}
	}()
	defer observability.Set(observability.Full)

	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "deploy_key")
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}

	// The origin check reads the list live: a write from another origin is
	// refused until that origin is added.
	if response := patchSettings(t, tower, `{"deploy_timeout": 130}`, "https://proxy.example"); response.Code != http.StatusForbidden {
		t.Fatalf("cross-origin PATCH before the change = %d, want 403", response.Code)
	}
	body := fmt.Sprintf(`{"ssh_key_file": %q, "heartbeat_interval": 15, "allowed_origins": ["https://proxy.example/"],
		"probes": [{"kind": "tcp", "target": "127.0.0.1:22", "interval": "5m"}]}`, keyFile)
	if response := patchSettings(t, tower, body, ""); response.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", response.Code, response.Body.String())
	}
	if tower.installer.KeyFile() != keyFile || tower.registry.HeartbeatInterval() != 15 || tower.agentService == nil {
		t.Fatalf("key=%q heartbeat=%d", tower.installer.KeyFile(), tower.registry.HeartbeatInterval())
	}
	if tower.probes.Load() == nil {
		t.Fatal("the probe runner was not started by the PATCH")
	}
	if response := patchSettings(t, tower, `{"deploy_timeout": 130}`, "https://proxy.example"); response.Code != http.StatusOK {
		t.Fatalf("PATCH from the newly allowed origin = %d %s", response.Code, response.Body.String())
	}

	// Refusals: an unreadable key, a bad probe, a list that locks this browser out.
	for name, test := range map[string]struct{ body, origin string }{
		"missing key":       {`{"ssh_key_file": "/nonexistent/key"}`, ""},
		"bad probe":         {`{"probes": [{"kind": "ping", "target": "x"}]}`, ""},
		"heartbeat too big": {`{"heartbeat_interval": 120}`, ""},
		"locks out browser": {`{"allowed_origins": []}`, "https://proxy.example"},
	} {
		response := patchSettings(t, tower, test.body, test.origin)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), errcode.SettingInvalid) {
			t.Errorf("%s: status %d body %s, want 400 setting_invalid", name, response.Code, response.Body.String())
		}
	}

	// Everything survives a restart.
	_ = tower.Close()
	closed = true
	cfg.Master.AgentGRPCPort = freePort(t)
	reopened, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.installer.KeyFile() != keyFile || reopened.registry.HeartbeatInterval() != 15 {
		t.Fatalf("after restart key=%q heartbeat=%d", reopened.installer.KeyFile(), reopened.registry.HeartbeatInterval())
	}
	if origins := reopened.allowedOrigins(); len(origins) != 1 || origins[0] != "https://proxy.example" {
		t.Fatalf("after restart origins = %v", origins)
	}
	if probes := reopened.currentProbes(); len(probes) != 1 || reopened.probes.Load() == nil {
		t.Fatalf("after restart probes = %+v", probes)
	}
}

func TestDirectTransfersSettingDefaultsOnAndPersists(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	cfg.Master.LocalAgent = false
	cfg.Master.AgentGRPCPort = freePort(t)
	tower, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	if on, _ := tower.towerInfoPayload()["direct_transfers"].(bool); !on {
		t.Fatal("direct transfers must be on by default")
	}
	if response := patchSettings(t, tower, `{"direct_transfers": false}`, ""); response.Code != http.StatusOK {
		t.Fatalf("PATCH = %d %s", response.Code, response.Body.String())
	}
	if !tower.directTransfersOff.Load() || tower.currentTowerSettings().DirectTransfers {
		t.Fatal("the PATCH did not turn direct transfers off")
	}
	_ = tower.Close()

	// A restart keeps the saved value.
	cfg.Master.AgentGRPCPort = freePort(t)
	again, err := New(cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if !again.directTransfersOff.Load() {
		t.Fatal("direct_transfers=false was not restored after a restart")
	}
}
