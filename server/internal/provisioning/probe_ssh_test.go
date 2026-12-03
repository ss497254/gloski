package provisioning

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/ss497254/gloski/internal/provisioning/sshtest"
)

func TestProbeReportsAgentState(t *testing.T) {
	f := newSSHFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	state, err := f.installer.Probe(ctx, f.target)
	if err != nil {
		t.Fatalf("Probe() on a bare device error = %v", err)
	}
	if state.Dir || state.Binary || state.Runnable || state.Running || state.PID != "" {
		t.Fatalf("Probe() on a bare device = %+v, want nothing installed", state)
	}

	f.install(t, false)

	state, err = f.installer.Probe(ctx, f.target)
	if err != nil {
		t.Fatalf("Probe() after install error = %v", err)
	}
	if !state.Dir || !state.Binary || !state.Runnable || !state.Running || state.PID == "" {
		t.Fatalf("Probe() after install = %+v, want a running agent", state)
	}
}

func TestAccessReportsAuthUserAndWritableDir(t *testing.T) {
	f := newSSHFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	state, err := f.installer.Access(ctx, f.target)
	if err != nil {
		t.Fatalf("Access() error = %v", err)
	}
	if state.Auth != "key "+f.installer.KeyFile() {
		t.Fatalf("Auth = %q, want the configured key", state.Auth)
	}
	if state.User == "" || !state.DirWritable || state.Dir == "" {
		t.Fatalf("Access() = %+v, want a user and a writable directory", state)
	}
}

func TestAccessReportsKeylessLogin(t *testing.T) {
	f := newSSHFixture(t)
	keyless, err := sshtest.StartKeyless("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { keyless.Close() })
	_, portText, _ := net.SplitHostPort(keyless.Addr())
	f.target.SSHPort, _ = strconv.Atoi(portText)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	state, err := f.installer.Access(ctx, f.target)
	if err != nil {
		t.Fatalf("Access() error = %v", err)
	}
	if state.Auth != AuthNone {
		t.Fatalf("Auth = %q, want %q", state.Auth, AuthNone)
	}
}
