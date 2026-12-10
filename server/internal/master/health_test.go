package master

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
)

func TestFailedParentHidesItsChildren(t *testing.T) {
	lines := []selfTestLine{
		{Key: "tailscale", Code: errcode.TailscaleDown, Status: diagWarning},
		{Key: "tailscale-api", Code: errcode.TailscaleAPIUnreachable, DependsOn: errcode.TailscaleDown, Status: diagWarning},
		{Key: "tailscale-dns", Code: errcode.TailscaleDNSUnknown, DependsOn: errcode.TailscaleAPIUnreachable, Status: diagWarning},
		{Key: "ssh", Code: errcode.SSHUnreachable, DependsOn: errcode.TailnetPeerOffline, Status: diagCritical},
		{Key: "peer", Code: errcode.TailnetPeerOffline, DependsOn: errcode.TailscaleDown, Status: diagOK},
		{Key: "key", Code: errcode.SSHKeyUnreadable, Status: diagCritical},
	}
	applyDependencies(lines)
	want := map[string]string{
		"tailscale":     "",
		"tailscale-api": errcode.TailscaleDown,
		"tailscale-dns": errcode.TailscaleDown, // the root, not the direct parent
		"ssh":           errcode.TailscaleDown, // through a passing parent
		"peer":          "",                    // passing lines are never hidden
		"key":           "",
	}
	for _, line := range lines {
		if line.HiddenBy != want[line.Key] {
			t.Errorf("%s hidden_by = %q, want %q", line.Key, line.HiddenBy, want[line.Key])
		}
	}
	// Only the unhidden lines decide the verdict.
	if got := selfTestStatus(lines[:3]); got != diagWarning {
		t.Fatalf("status = %q, want warning from the root alone", got)
	}
	if got := selfTestStatus([]selfTestLine{lines[0], lines[3]}); got != diagWarning {
		t.Fatalf("a hidden critical child must not raise the verdict, got %q", got)
	}
}

func TestSelfTestReportsNetworkChecksWithCodes(t *testing.T) {
	restore := lookupInterface
	lookupInterface = func(string) (*net.Interface, error) { return nil, errors.New("no such interface") }
	defer func() { lookupInterface = restore }()

	tower := newRoutesTower(t)
	result := tower.selfTest(context.Background())
	lines := map[string]selfTestLine{}
	for _, line := range result.Lines {
		lines[line.Key] = line
		if failing(line) && (line.Advice == "" || line.Summary == "" || line.Code == "" || line.Action == nil || line.Action.Label == "" || !healthActionKinds[line.Action.Kind]) {
			t.Errorf("failing line %q needs a summary, a code, advice and a known action: %+v", line.Key, line)
		}
	}
	want := map[string]string{
		"tailscale":       errcode.TailscaleDown,
		"tailscale-api":   errcode.TailscaleAPIUnreachable,
		"tailscale-dns":   errcode.TailscaleDNSUnknown,
		"agent-address":   errcode.AgentURLMissing,
		"agent-url-local": errcode.AgentURLNotLocal,
		"ssh-key":         errcode.SSHKeyUnreadable,
		"data-dir":        errcode.DataDirNotWritable,
	}
	for key, code := range want {
		line, ok := lines[key]
		if !ok {
			t.Fatalf("missing self-test line %q", key)
		}
		if line.Code != code || line.Severity == "" {
			t.Errorf("%s code=%q severity=%q, want code %q", key, line.Code, line.Severity, code)
		}
	}
	// No tailscale0 and no agent URL: Tailscale is the root cause, and the
	// missing agent address it causes is hidden behind it.
	if lines["tailscale"].Status != diagWarning {
		t.Fatalf("tailscale = %+v, want a warning", lines["tailscale"])
	}
	if lines["agent-address"].HiddenBy != errcode.TailscaleDown {
		t.Fatalf("agent-address hidden_by = %q, want %q", lines["agent-address"].HiddenBy, errcode.TailscaleDown)
	}

	// With an explicit agent URL the master does not need Tailscale.
	tower.agentGRPCURLOverride.Store("http://127.0.0.1:9090")
	result = tower.selfTest(context.Background())
	for _, line := range result.Lines {
		if line.Key == "tailscale" && line.Status != diagSkipped {
			t.Fatalf("tailscale with an agent URL = %+v, want skipped", line)
		}
	}
}

func TestAccessCheckHidesSSHFailureBehindTailscale(t *testing.T) {
	restore := lookupInterface
	lookupInterface = func(string) (*net.Interface, error) { return nil, errors.New("no such interface") }
	defer func() { lookupInterface = restore }()

	tower := newRoutesTower(t)
	// A MagicDNS name that does not resolve: on the tailnet, and unreachable.
	deployment := &fleet.Deployment{
		ID: "deploy-tailnet", Name: "tailnet-box", Host: "tailnet-box.example.ts.net", SSHPort: 22,
		MasterURL: "http://127.0.0.1:9090", Status: fleet.DeployRunning,
	}
	if err := tower.registry.CreateDeployment(deployment); err != nil {
		t.Fatal(err)
	}
	registered, err := tower.registry.Register(fleet.RegisterRequest{
		JoinToken: tower.registry.JoinToken(), Name: "tailnet-box", DeployID: deployment.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Before a check runs, GET only lists the device.
	report := accessRequest(t, tower, http.MethodGet)
	if report.CheckedAt != nil {
		t.Fatalf("GET before any check has checked_at %v", report.CheckedAt)
	}

	report = accessRequest(t, tower, http.MethodPost)
	if report.CheckedAt == nil || len(report.Master) == 0 {
		t.Fatalf("POST report = %+v, want a check time and the master's Tailscale lines", report)
	}
	var found bool
	for _, device := range report.Devices {
		if device.DeviceID != registered.DeviceID {
			continue
		}
		for _, line := range device.Checks {
			if line.Key == "ssh" {
				found = true
				if line.Code != errcode.SSHUnreachable || line.HiddenBy != errcode.TailscaleDown {
					t.Fatalf("ssh line = %+v, want ssh_unreachable hidden by tailscale_down", line)
				}
			}
		}
	}
	if !found {
		t.Fatalf("no ssh line for the tailnet device: %+v", report.Devices)
	}
}

func accessRequest(t *testing.T, tower *Tower, method string) accessReport {
	t.Helper()
	request := httptest.NewRequest(method, "/api/health/access", nil)
	request.Host = "127.0.0.1:8080"
	response := httptest.NewRecorder()
	tower.Router().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("%s /api/health/access status = %d, body = %s", method, response.Code, response.Body.String())
	}
	var envelope struct {
		Data accessReport `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data
}

func TestOfflineDeviceErrorCarriesCode(t *testing.T) {
	tower := newRoutesTower(t)
	registered, err := tower.registry.Register(fleet.RegisterRequest{JoinToken: tower.registry.JoinToken(), Name: "gone"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/devices/"+registered.DeviceID+"/api/system/processes", nil)
	request.Host = "127.0.0.1:8080"
	response := httptest.NewRecorder()
	tower.Router().ServeHTTP(response, request)
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusBadGateway || body.Code != errcode.AgentOffline || body.Error == "" {
		t.Fatalf("status %d body %+v, want 502 with code agent_offline", response.Code, body)
	}
}

func TestLogsEndpointFiltersByCode(t *testing.T) {
	tower := newRoutesTower(t)
	if tower.logStore == nil {
		t.Skip("log store unavailable")
	}
	registered, err := tower.registry.Register(fleet.RegisterRequest{JoinToken: tower.registry.JoinToken(), Name: "quiet"})
	if err != nil {
		t.Fatal(err)
	}
	// An offline device answers 502 agent_offline; its api line carries the code.
	request := httptest.NewRequest(http.MethodGet, "/api/devices/"+registered.DeviceID+"/api/system/processes", nil)
	request.Host = "127.0.0.1:8080"
	tower.Router().ServeHTTP(httptest.NewRecorder(), request)
	tower.logStore.Flush()

	request = httptest.NewRequest(http.MethodGet, "/api/logs?code="+errcode.AgentOffline, nil)
	request.Host = "127.0.0.1:8080"
	response := httptest.NewRecorder()
	tower.Router().ServeHTTP(response, request)
	var envelope struct {
		Data struct {
			Logs []struct {
				Message string `json:"msg"`
				Code    string `json:"code"`
			} `json:"logs"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Data.Logs) == 0 {
		t.Fatal("no log lines with code agent_offline")
	}
	for _, line := range envelope.Data.Logs {
		if line.Code != errcode.AgentOffline {
			t.Fatalf("line %+v does not carry the filtered code", line)
		}
	}
}
