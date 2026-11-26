package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/logger"
)

func TestTowerSettingsPersistAndApplyLive(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.DataDir = dir
	cfg.Master.LocalAgent = false
	cfg.Master.AgentGRPCHost = "127.0.0.1"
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

	body := []byte(`{"log_level":"debug","device_timeout":75,"deploy_timeout":180}`)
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
			LogLevel      string `json:"log_level"`
			DeviceTimeout int    `json:"device_timeout"`
			DeployTimeout int    `json:"deploy_timeout"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Data.LogLevel != "debug" || env.Data.DeviceTimeout != 75 || env.Data.DeployTimeout != 180 {
		t.Fatalf("unexpected settings response: %+v", env.Data)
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
	if env.Data.LogLevel != "debug" || env.Data.DeviceTimeout != 75 || env.Data.DeployTimeout != 180 {
		t.Fatalf("persisted settings not restored on reopen: %+v", env.Data)
	}
}
