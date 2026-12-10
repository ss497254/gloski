package agentdist

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
)

func TestBuildPrefersEmbedded(t *testing.T) {
	dist := New(fstest.MapFS{"gloski-agent-linux-arm64": {Data: []byte("arm build")}}, "")
	build := dist.Build("arm64")
	if build == nil || string(build.Data) != "arm build" || len(build.SHA256) != 64 {
		t.Fatalf("Build(arm64) = %+v", build)
	}
	if dist.Build("arm") != nil {
		t.Fatal("Build(arm) should be nil when nothing is embedded")
	}
	if got := dist.Builds(); len(got) != 1 || got[0] != "arm64" {
		t.Fatalf("Builds() = %v", got)
	}
}

// Builds are stored gzip-compressed; Build decompresses and Hash agrees
// without retaining the bytes.
func TestBuildGzippedEmbedded(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	_, _ = gz.Write([]byte("amd build"))
	_ = gz.Close()
	dist := New(fstest.MapFS{"gloski-agent-linux-amd64.gz": {Data: buf.Bytes()}}, "")
	hash, ok := dist.Hash("amd64")
	if !ok || len(hash) != 64 {
		t.Fatalf("Hash(amd64) = %q, %v", hash, ok)
	}
	build := dist.Build("amd64")
	if build == nil || string(build.Data) != "amd build" || build.SHA256 != hash {
		t.Fatalf("Build(amd64) = %+v, hash %q", build, hash)
	}
	if got := dist.Builds(); len(got) != 1 || got[0] != "amd64" {
		t.Fatalf("Builds() = %v", got)
	}
}

// The scripts must at least parse, with awkward values in every field.
func TestScriptsAreValidShell(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dist := New(nil, "")
	scripts := map[string]string{
		"install": dist.InstallScript(InstallParams{
			MasterURL: "http://tower:9090",
			JoinToken: "tok'en", Name: `it's "a" $HOME box`, DeployID: "id",
		}),
		"uninstall": UninstallScript("", false),
		"stop":      UninstallScript("/opt/gloski", true),
	}
	for name, script := range scripts {
		if strings.Contains(script, "@@") {
			t.Errorf("%s script has an unfilled placeholder", name)
		}
		path := filepath.Join(t.TempDir(), name+".sh")
		if err := os.WriteFile(path, []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command("sh", "-n", path).CombinedOutput(); err != nil {
			t.Errorf("%s script does not parse: %v\n%s", name, err, output)
		}
	}
}

func TestInstallScriptUsesSuppliedConfig(t *testing.T) {
	dist := New(nil, "")
	merged := `{"agent":{"join_token":"kept","port":18099}}`
	script := dist.InstallScript(InstallParams{ConfigJSON: merged})
	if !strings.Contains(script, `"port":18099`) || !strings.Contains(script, `"join_token":"kept"`) {
		t.Fatalf("script did not use the merged config: %s", script)
	}
	if strings.Contains(script, `"master_url"`) {
		t.Fatalf("generated config should have been replaced: %s", script)
	}
}

func TestInstallRollsBackOnChecksumFailure(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	oldBinary := []byte("previous agent binary")
	oldConfig := []byte(`{"agent":{"port":19999}}`)
	for name, content := range map[string][]byte{
		"gloski-agent":        oldBinary,
		"agent.json":          oldConfig,
		"gloski-agent.upload": []byte("#!/bin/sh\nexit 0\n"),
	} {
		mode := os.FileMode(0600)
		if name != "agent.json" {
			mode = 0755
		}
		if err := os.WriteFile(filepath.Join(dir, name), content, mode); err != nil {
			t.Fatal(err)
		}
	}

	script := New(nil, "").InstallScript(InstallParams{Dir: dir, ConfigJSON: string(oldConfig)})
	script = regexp.MustCompile(`(?m)^SHA_(amd64|arm64|arm)=.*$`).ReplaceAllString(script, "SHA_$1='deadbeef'")
	scriptPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", scriptPath).CombinedOutput()
	if err == nil {
		t.Fatalf("a bad checksum must fail the install: %s", output)
	}
	if !strings.Contains(string(output), "replace:") {
		t.Fatalf("failure did not name its phase: %s", output)
	}
	if !strings.Contains(string(output), "restored the previous agent files") {
		t.Fatalf("rollback was not reported: %s", output)
	}

	gotBinary, err := os.ReadFile(filepath.Join(dir, "gloski-agent"))
	if err != nil || !bytes.Equal(gotBinary, oldBinary) {
		t.Fatalf("previous binary was not restored: %q, %v", gotBinary, err)
	}
	gotConfig, err := os.ReadFile(filepath.Join(dir, "agent.json"))
	if err != nil || !bytes.Equal(gotConfig, oldConfig) {
		t.Fatalf("previous config was not restored: %q, %v", gotConfig, err)
	}
	for _, leftover := range []string{"gloski-agent.bak", "agent.json.bak", "gloski-agent.upload"} {
		if _, err := os.Stat(filepath.Join(dir, leftover)); !os.IsNotExist(err) {
			t.Errorf("rollback left %s behind: %v", leftover, err)
		}
	}
	staged, err := filepath.Glob(filepath.Join(dir, ".gloski-agent.*"))
	if err != nil || len(staged) != 0 {
		t.Errorf("rollback left staging files behind: %v, %v", staged, err)
	}
}

func TestInstallRollsBackFreshInstall(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gloski-agent.upload"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}

	script := New(nil, "").InstallScript(InstallParams{Dir: dir})
	script = regexp.MustCompile(`(?m)^SHA_(amd64|arm64|arm)=.*$`).ReplaceAllString(script, "SHA_$1='deadbeef'")
	scriptPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", scriptPath).CombinedOutput()
	if err == nil {
		t.Fatalf("a bad checksum must fail the install: %s", output)
	}
	if !strings.Contains(string(output), "removed the partial install") {
		t.Fatalf("fresh-install rollback was not reported: %s", output)
	}
	for _, leftover := range []string{
		"gloski-agent", "agent.json", "gloski-agent.sha256", "gloski-agent.bak",
		"agent.json.bak", "gloski-agent.sha256.bak", "gloski-agent.upload", "agent.json.new",
	} {
		if _, err := os.Stat(filepath.Join(dir, leftover)); !os.IsNotExist(err) {
			t.Errorf("failed fresh install left %s behind: %v", leftover, err)
		}
	}
}

func TestInstallIdempotentAndUninstallCleansUp(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	arch := runtime.GOARCH
	if runtime.GOOS != "linux" || (arch != "amd64" && arch != "arm64" && arch != "arm") {
		t.Skip("installer only supports Linux architectures")
	}

	dir := filepath.Join(t.TempDir(), "gloski-agent")
	// Stay in the interpreter: exec'ing another binary would make the process
	// unrecognisable to the installer's /proc identity check.
	fakeAgent := []byte("#!/bin/sh\n[ \"$1\" = \"-v\" ] && exit 0\nwhile :; do sleep 1; done\n")
	dist := New(fstest.MapFS{"gloski-agent-linux-" + arch: {Data: fakeAgent}}, "")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	uploadPath := filepath.Join(dir, "gloski-agent.upload")
	if err := os.WriteFile(uploadPath, fakeAgent, 0755); err != nil {
		t.Fatal(err)
	}

	runScript := func(name, script string) []byte {
		t.Helper()
		path := filepath.Join(t.TempDir(), name+".sh")
		if err := os.WriteFile(path, []byte(script), 0600); err != nil {
			t.Fatal(err)
		}
		output, err := exec.Command("sh", path).CombinedOutput()
		if err != nil {
			t.Fatalf("%s failed: %v\n%s", name, err, output)
		}
		return output
	}
	config := `{"agent":{"join_token":"test"}}`
	output := runScript("install", dist.InstallScript(InstallParams{Dir: dir, ConfigJSON: config}))
	if !strings.Contains(string(output), "GLOSKI_INSTALLED") {
		t.Fatalf("install did not report success: %s", output)
	}
	pidPath := filepath.Join(dir, "agent.pid")
	pidRaw, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("agent pid file missing: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidRaw)))
	if err != nil {
		t.Fatalf("invalid agent pid %q: %v", pidRaw, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("installed agent is not running: %v", err)
	}

	output = runScript("reinstall", dist.InstallScript(InstallParams{Dir: dir, ConfigJSON: config}))
	if !strings.Contains(string(output), "started=no") {
		t.Fatalf("unchanged reinstall should leave the agent running: %s", output)
	}
	pidAfter, err := os.ReadFile(pidPath)
	if err != nil || strings.TrimSpace(string(pidAfter)) != strconv.Itoa(pid) {
		t.Fatalf("unchanged reinstall changed agent pid: %q, %v", pidAfter, err)
	}

	output = runScript("uninstall", UninstallScript(dir, false))
	if !strings.Contains(string(output), "GLOSKI_UNINSTALLED") {
		t.Fatalf("uninstall did not report success: %s", output)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("uninstall left agent directory behind: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("uninstalled agent pid %d is still running", pid)
}

func TestInstallIgnoresStalePidOwnedByAnotherProcess(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	arch := runtime.GOARCH
	if runtime.GOOS != "linux" || (arch != "amd64" && arch != "arm64" && arch != "arm") {
		t.Skip("installer only supports Linux architectures")
	}

	dir := filepath.Join(t.TempDir(), "gloski")
	fakeAgent := []byte("#!/bin/sh\n[ \"$1\" = \"-v\" ] && exit 0\nwhile :; do sleep 1; done\n")
	dist := New(fstest.MapFS{"gloski-agent-linux-" + arch: {Data: fakeAgent}}, "")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gloski-agent.upload"), fakeAgent, 0755); err != nil {
		t.Fatal(err)
	}

	unrelated := exec.Command("sleep", "30")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	stalePID := unrelated.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(stalePID, syscall.SIGKILL)
		_, _ = unrelated.Process.Wait()
	})
	pidPath := filepath.Join(dir, "agent.pid")
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(stalePID)), 0644); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(scriptPath, []byte(dist.InstallScript(InstallParams{Dir: dir})), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("install failed: %v\n%s", err, output)
	}
	if !strings.Contains(string(output), "started=yes") {
		t.Fatalf("install did not start a fresh agent: %s", output)
	}
	if err := syscall.Kill(stalePID, 0); err != nil {
		t.Fatalf("install killed the unrelated process holding the stale pid: %v", err)
	}
	raw, err := os.ReadFile(pidPath)
	if err != nil {
		t.Fatalf("agent pid file missing: %v", err)
	}
	newPID, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || newPID == stalePID {
		t.Fatalf("agent pid file still points at the stale pid: %q, %v", raw, err)
	}
	t.Cleanup(func() { _ = syscall.Kill(newPID, syscall.SIGKILL) })
}

func TestInstallScriptNamesPhases(t *testing.T) {
	script := New(nil, "").InstallScript(InstallParams{})
	for _, phase := range []string{"PHASE=platform", "PHASE=prepare", "PHASE=binary", "PHASE=config", "PHASE=replace", "PHASE=start"} {
		if !strings.Contains(script, phase) {
			t.Errorf("install script is missing %s", phase)
		}
	}
}

func TestUninstallStopsDetachedServicesAndRemovesDir(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := filepath.Join(t.TempDir(), "gloski-install")
	svcDir := filepath.Join(dir, "data", "services", "svc-1")
	if err := os.MkdirAll(svcDir, 0755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("sleep", "30")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
	})

	statRaw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	idx := strings.LastIndexByte(string(statRaw), ')')
	fields := strings.Fields(string(statRaw[idx+2:]))
	startTime, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		t.Fatal(err)
	}

	meta := fmt.Sprintf(`{"id":"svc-1","pid":%d,"start_time":%d}`, pid, startTime)
	if err := os.WriteFile(filepath.Join(svcDir, "meta.json"), []byte(meta), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}

	scriptPath := filepath.Join(t.TempDir(), "uninstall.sh")
	if err := os.WriteFile(scriptPath, []byte(UninstallScript(dir, false)), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", scriptPath).CombinedOutput()
	if err != nil {
		t.Fatalf("uninstall failed: %v\n%s", err, output)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("uninstall left install directory %s behind: %v", dir, err)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("detached pid %d was not stopped by uninstall script", pid)
	}
}
