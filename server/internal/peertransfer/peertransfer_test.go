package peertransfer

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func writeTemp(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.bin")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func waitClosed(t *testing.T, server *Server, port int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
		if err != nil && server.Active() == 0 {
			return
		}
		if conn != nil {
			_ = conn.Close()
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("listener on port %d still open (active %d)", port, server.Active())
}

func TestServeAndPull(t *testing.T) {
	content := bytes.Repeat([]byte("gloski"), 200000)
	server := NewServer()
	port, size, err := server.Serve("id-1", writeTemp(t, content), time.Minute)
	if err != nil || size != int64(len(content)) {
		t.Fatalf("serve: %v size %d", err, size)
	}

	var got bytes.Buffer
	// The first address refuses; the second serves.
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	_ = dead.Close()
	result := Pull(context.Background(), "id-1", []string{deadAddr, "127.0.0.1:" + strconv.Itoa(port)}, time.Second,
		func(r io.Reader) (int64, error) { return io.Copy(&got, r) }, nil)
	if result.Err != nil || result.NotStarted || result.Bytes != int64(len(content)) || !bytes.Equal(got.Bytes(), content) {
		t.Fatalf("pull: %+v (%d bytes)", result, got.Len())
	}
	if result.Address != "127.0.0.1:"+strconv.Itoa(port) {
		t.Errorf("address = %q", result.Address)
	}
	// The listener closes after the one transfer.
	waitClosed(t, server, port)
}

func TestPullWrongIDIsNotStarted(t *testing.T) {
	server := NewServer()
	port, _, err := server.Serve("right", writeTemp(t, []byte("x")), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Stop("right")
	result := Pull(context.Background(), "wrong", []string{"127.0.0.1:" + strconv.Itoa(port)}, time.Second,
		func(r io.Reader) (int64, error) { t.Fatal("must not write"); return 0, nil }, nil)
	if !result.NotStarted || result.Err == nil {
		t.Fatalf("wrong id: %+v", result)
	}
}

func TestPullUnroutableAddressIsNotStarted(t *testing.T) {
	// 192.0.2.0/24 is TEST-NET-1: never routed, so the dial times out.
	started := time.Now()
	result := Pull(context.Background(), "x", []string{"192.0.2.1:9"}, 300*time.Millisecond,
		func(r io.Reader) (int64, error) { return 0, nil }, nil)
	if !result.NotStarted || result.Err == nil {
		t.Fatalf("unroutable: %+v", result)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("dial timeout not honoured: %v", time.Since(started))
	}
	if result := Pull(context.Background(), "x", nil, time.Second, nil, nil); !result.NotStarted {
		t.Fatalf("no addresses: %+v", result)
	}
}

func TestIdleListenerCloses(t *testing.T) {
	server := NewServer()
	port, _, err := server.Serve("idle", writeTemp(t, []byte("x")), 150*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	waitClosed(t, server, port)
}

func TestStopBreaksTransfer(t *testing.T) {
	content := bytes.Repeat([]byte("z"), 32<<20)
	server := NewServer()
	port, _, err := server.Serve("stop", writeTemp(t, content), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	result := Pull(context.Background(), "stop", []string{"127.0.0.1:" + strconv.Itoa(port)}, time.Second,
		func(r io.Reader) (int64, error) {
			buffer := make([]byte, 1024)
			n, err := r.Read(buffer)
			if err != nil {
				return int64(n), err
			}
			server.Stop("stop")
			m, err := io.Copy(io.Discard, r)
			return int64(n) + m, err
		}, nil)
	if result.Err == nil || result.NotStarted {
		t.Fatalf("stopped transfer: %+v", result)
	}
	waitClosed(t, server, port)
}

func TestRankAddress(t *testing.T) {
	cases := []struct {
		ip    string
		iface string
		rank  int
		ok    bool
	}{
		{"100.101.102.103", "tailscale0", 0, true},
		{"fd7a:115c:a1e0::1", "tailscale0", 0, true},
		{"192.168.1.5", "eth0", 1, true},
		{"172.17.0.1", "docker0", 5, true},
		{"203.0.113.9", "eth0", 2, true},
		{"2001:db8::1", "eth0", 3, true},
		{"127.0.0.1", "lo", 0, false},
		{"fe80::1", "eth0", 0, false},
		{"169.254.1.1", "eth0", 0, false},
	}
	for _, c := range cases {
		rank, ok := rankAddress(netip.MustParseAddr(c.ip), c.iface)
		if ok != c.ok || (ok && rank != c.rank) {
			t.Errorf("%s on %s: rank %d ok %v, want %d %v", c.ip, c.iface, rank, ok, c.rank, c.ok)
		}
	}
}

func TestPullBrokenBeforeFirstByteIsNotStarted(t *testing.T) {
	server := NewServer()
	port, _, err := server.Serve("early", writeTemp(t, []byte("payload")), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	address := "127.0.0.1:" + strconv.Itoa(port)
	result := Pull(context.Background(), "early", []string{address}, time.Second,
		func(r io.Reader) (int64, error) { return 0, os.ErrPermission }, nil)
	if !result.NotStarted || result.Address != address || result.Err == nil {
		t.Fatalf("broken before the first byte: %+v", result)
	}
}

func TestServeAndPullEmptyFile(t *testing.T) {
	server := NewServer()
	port, size, err := server.Serve("empty", writeTemp(t, nil), time.Minute)
	if err != nil || size != 0 {
		t.Fatalf("serve: %v %d", err, size)
	}
	var got bytes.Buffer
	result := Pull(context.Background(), "empty", []string{"127.0.0.1:" + strconv.Itoa(port)}, time.Second,
		func(r io.Reader) (int64, error) { return io.Copy(&got, r) }, nil)
	if result.Err != nil || result.NotStarted || result.Bytes != 0 {
		t.Fatalf("empty: %+v", result)
	}
	waitClosed(t, server, port)
}
