package master

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/routine"
)

// The agent port carries two protocols. Agents speak gRPC over HTTP/2, which
// always opens with the bytes "PRI "; anything else is a plain HTTP request
// for the install script or an agent binary. splitListener looks at the first
// bytes of each connection and hands it to the right server.
func splitListener(listener net.Listener) (grpcSide, httpSide net.Listener) {
	closed := make(chan struct{})
	var once sync.Once
	closeAll := func() error {
		once.Do(func() { close(closed) })
		return listener.Close()
	}
	grpcConns := make(chan net.Conn)
	httpConns := make(chan net.Conn)

	go routine.SafeWrap(func() {
		// A panic here must still release readers waiting on the two listeners.
		defer func() { once.Do(func() { close(closed) }) }()
		for {
			conn, err := listener.Accept()
			if err != nil {
				once.Do(func() { close(closed) })
				return
			}
			go routine.SafeWrap(func() {
				delivered := false
				defer func() {
					if !delivered {
						_ = conn.Close()
					}
				}()
				_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
				reader := bufio.NewReader(conn)
				head, err := reader.Peek(4)
				if err != nil {
					_ = conn.Close()
					return
				}
				_ = conn.SetReadDeadline(time.Time{})
				target := httpConns
				if string(head) == "PRI " {
					target = grpcConns
				}
				select {
				case target <- &peekedConn{Conn: conn, reader: reader}:
					delivered = true
				case <-closed:
					_ = conn.Close()
				}
			})
		}
	})

	return &chanListener{conns: grpcConns, closed: closed, close: closeAll, addr: listener.Addr()},
		&chanListener{conns: httpConns, closed: closed, close: closeAll, addr: listener.Addr()}
}

type peekedConn struct {
	net.Conn
	reader *bufio.Reader
}

// Read reads through the peeked prefix before the underlying connection.
func (c *peekedConn) Read(p []byte) (int, error) { return c.reader.Read(p) }

type chanListener struct {
	conns  chan net.Conn
	closed chan struct{}
	close  func() error
	addr   net.Addr
}

// Accept waits for a connection routed to this side.
func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close closes the shared listener.
func (l *chanListener) Close() error { return l.close() }

// Addr returns the address of the shared listener.
func (l *chanListener) Addr() net.Addr { return l.addr }

// agentHTTPHandler serves plain HTTP on the agent port.
func (t *Tower) agentHTTPHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "ok")
	})

	// File contents travel here, not on the gRPC stream. The agent is the
	// client for both directions; the one-time id from the stream selects the
	// transfer.
	mux.HandleFunc("POST /agent/transfer/{id}", t.deviceAPI.handleAgentTransfer)
	mux.HandleFunc("GET /agent/transfer/{id}", t.deviceAPI.handleAgentTransfer)

	// The agent port carries file transfers. Log who called it and how long it
	// took, never the bytes. Callers on the master's own sockets are recorded
	// with their device IP and the trace from the gRPC command.
	return httpapi.Logging(mux)
}

// localAgentBinary returns the agent the master runs for its own machine: the
// build it serves to devices, written into the data directory, so the master
// and its own agent can never be different versions.
func (t *Tower) localAgentBinary() string {
	build := t.dist.Build(runtime.GOARCH)
	if build == nil || runtime.GOOS != "linux" {
		return t.agentBinary
	}
	path := filepath.Join(t.cfg.DataDir, "gloski-agent")
	temp := path + ".new"
	_ = os.Remove(temp)
	if fileSHA256(path) == build.SHA256 {
		return path
	}
	if err := os.WriteFile(temp, build.Data, 0755); err != nil {
		_ = os.Remove(temp)
		logger.Error("Cannot write local agent binary: %v", err)
		return ""
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		logger.Error("Cannot place local agent binary: %v", err)
		return ""
	}
	return path
}

func fileSHA256(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.Copy(sum, file); err != nil {
		return ""
	}
	return hex.EncodeToString(sum.Sum(nil))
}
