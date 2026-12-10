// Package peertransfer moves one file directly from one device to another,
// for a copy between devices. The source device serves the file on a
// short-lived listener protected by a one-time id; the target device pulls
// it over plain HTTP. The master only arranges the meeting: it asks the
// source to serve, passes the addresses to the target and, when the target
// cannot connect, copies the file through itself instead.
//
// Agents stay stateless: a listener lives only for one transfer.
package peertransfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultIdleTimeout closes a listener nobody fetched from, or a transfer
// that stopped making progress.
const DefaultIdleTimeout = 60 * time.Second

// DefaultDialTimeout is how long the target waits for each address.
const DefaultDialTimeout = 2 * time.Second

// pathPrefix is the URL path the source serves; the id follows it.
const pathPrefix = "/peer/transfer/"

// lastGoodAddress remembers which address answered for a given source
// address set, so the next file of a folder copy tries the working address
// first instead of paying a dial timeout per file on dead addresses. Keyed
// by the joined address list; bounded by clearing when it grows.
var lastGoodAddress = struct {
	sync.Mutex
	bySet map[string]string
}{bySet: make(map[string]string)}

func reorderByLastGood(addresses []string) []string {
	if len(addresses) < 2 {
		return addresses
	}
	key := strings.Join(addresses, ",")
	lastGoodAddress.Lock()
	good := lastGoodAddress.bySet[key]
	lastGoodAddress.Unlock()
	if good == "" {
		return addresses
	}
	out := make([]string, 0, len(addresses))
	out = append(out, good)
	for _, address := range addresses {
		if address != good {
			out = append(out, address)
		}
	}
	if len(out) != len(addresses) {
		return addresses
	}
	return out
}

func rememberGoodAddress(addresses []string, good string) {
	if len(addresses) < 2 || good == "" {
		return
	}
	key := strings.Join(addresses, ",")
	lastGoodAddress.Lock()
	defer lastGoodAddress.Unlock()
	if len(lastGoodAddress.bySet) >= 64 {
		lastGoodAddress.bySet = make(map[string]string)
	}
	lastGoodAddress.bySet[key] = good
}

// Server keeps the listeners of the transfers this device is serving.
type Server struct {
	mu      sync.Mutex
	serving map[string]*serving
}

type serving struct {
	id      string
	file    *os.File
	size    int64
	server  *http.Server
	idle    time.Duration
	timerMu sync.Mutex
	timer   *time.Timer
	started atomic.Bool
	once    sync.Once
	onClose func()
}

// NewServer returns a server with no transfers.
func NewServer() *Server {
	return &Server{serving: make(map[string]*serving)}
}

// Serve opens absPath and a listener on an ephemeral port on all addresses,
// and serves the file once to whoever presents id. It returns the port and
// the file size. The listener closes after the transfer, after idle without
// a request or without progress, or on Stop.
func (s *Server) Serve(id, absPath string, idle time.Duration) (int, int64, error) {
	if id == "" {
		return 0, 0, errors.New("transfer id is required")
	}
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}
	file, err := os.Open(absPath)
	if err != nil {
		return 0, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return 0, 0, err
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return 0, 0, fmt.Errorf("%s is not a regular file", absPath)
	}
	listener, err := net.Listen("tcp", ":0")
	if err != nil {
		_ = file.Close()
		return 0, 0, err
	}

	entry := &serving{id: id, file: file, size: info.Size(), idle: idle}
	entry.server = &http.Server{Handler: http.HandlerFunc(entry.handle), ReadHeaderTimeout: 10 * time.Second}
	entry.onClose = func() {
		s.mu.Lock()
		if s.serving[id] == entry {
			delete(s.serving, id)
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	if old := s.serving[id]; old != nil {
		s.mu.Unlock()
		_ = listener.Close()
		_ = file.Close()
		return 0, 0, errors.New("transfer id is already being served")
	}
	s.serving[id] = entry
	entry.timerMu.Lock()
	entry.timer = time.AfterFunc(idle, entry.close)
	entry.timerMu.Unlock()
	s.mu.Unlock()

	go func() { _ = entry.server.Serve(listener) }()
	return listener.Addr().(*net.TCPAddr).Port, info.Size(), nil
}

// Stop closes the listener of id and breaks a transfer in progress.
func (s *Server) Stop(id string) {
	s.mu.Lock()
	entry := s.serving[id]
	s.mu.Unlock()
	if entry != nil {
		entry.close()
	}
}

// Active is the number of open listeners (for tests and logs).
func (s *Server) Active() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.serving)
}

func (e *serving) close() {
	e.once.Do(func() {
		e.stopTimer()
		// Close, not Shutdown: a cancelled transfer must break the peer's
		// read at once.
		_ = e.server.Close()
		_ = e.file.Close()
		e.onClose()
	})
}

// stopTimer stops the idle timer, which may still be being set by Serve.
func (e *serving) stopTimer() {
	e.timerMu.Lock()
	defer e.timerMu.Unlock()
	if e.timer != nil {
		e.timer.Stop()
	}
}

// handle sends the file once. Every write pushes the idle deadline forward,
// so a stalled peer is dropped while a slow but moving one is not.
func (e *serving) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != pathPrefix+e.id {
		http.NotFound(w, r)
		return
	}
	if !e.started.CompareAndSwap(false, true) {
		http.Error(w, "transfer already taken", http.StatusGone)
		return
	}
	defer func() { go e.close() }()
	e.stopTimer()

	controller := http.NewResponseController(w)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(e.size))
	w.WriteHeader(http.StatusOK)
	reader := io.LimitReader(e.file, e.size)
	buffer := make([]byte, 256<<10)
	for {
		n, err := reader.Read(buffer)
		if n > 0 {
			_ = controller.SetWriteDeadline(time.Now().Add(e.idle))
			if _, werr := w.Write(buffer[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			// A short file (truncated while being sent) ends the response
			// early; the declared length makes the peer see the failure.
			return
		}
	}
}

// Addresses lists this device's addresses a peer might reach, best first:
// Tailscale, then private LAN, then other IPv4, then IPv6, then container
// and VM bridges. Loopback, link-local and multicast addresses are left out.
// Tests replace it.
var Addresses = func() []string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	type candidate struct {
		ip   netip.Addr
		rank int
	}
	var found []candidate
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			prefix, err := netip.ParsePrefix(addr.String())
			if err != nil {
				continue
			}
			ip := prefix.Addr().Unmap()
			if rank, ok := rankAddress(ip, iface.Name); ok {
				found = append(found, candidate{ip: ip, rank: rank})
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].rank < found[j].rank })
	list := make([]string, 0, len(found))
	seen := map[netip.Addr]bool{}
	for _, c := range found {
		if !seen[c.ip] {
			seen[c.ip] = true
			list = append(list, c.ip.String())
		}
	}
	return list
}

var (
	tailscaleV4 = netip.MustParsePrefix("100.64.0.0/10")
	tailscaleV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// rankAddress orders an address for Addresses; ok is false for one a peer
// can never use.
func rankAddress(ip netip.Addr, iface string) (int, bool) {
	if !ip.IsValid() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() {
		return 0, false
	}
	bridge := false
	for _, prefix := range []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "podman", "lxc"} {
		if strings.HasPrefix(iface, prefix) {
			bridge = true
		}
	}
	switch {
	case tailscaleV4.Contains(ip) || tailscaleV6.Contains(ip):
		return 0, true
	case bridge:
		return 5, true
	case ip.Is4() && ip.IsPrivate():
		return 1, true
	case ip.Is4():
		return 2, true
	default:
		return 3, true
	}
}

// Result is the outcome of one Pull.
type Result struct {
	Bytes int64
	// Address is the host:port that served the file.
	Address string
	// NotStarted is set when nothing was written: no address answered with
	// the file (Address is empty), or the pull failed before its first byte.
	// Another path can be tried.
	NotStarted bool
	Err        error
}

// Pull fetches transfer id from the first address that answers and hands the
// body to write, which stores it and returns the bytes written. progress, if
// set, is called with the running byte count about once a second.
func Pull(ctx context.Context, id string, addresses []string, dialTimeout time.Duration, write func(io.Reader) (int64, error), progress func(int64)) Result {
	if dialTimeout <= 0 {
		dialTimeout = DefaultDialTimeout
	}
	if len(addresses) == 0 {
		return Result{NotStarted: true, Err: errors.New("the source device reported no address")}
	}
	original := addresses
	addresses = reorderByLastGood(addresses)
	var failures []string
	for _, address := range addresses {
		if ctx.Err() != nil {
			return Result{NotStarted: true, Err: ctx.Err()}
		}
		response, err := fetch(ctx, address, id, dialTimeout)
		if err != nil {
			failures = append(failures, address+": "+err.Error())
			continue
		}
		counter := &progressReader{reader: response.Body, progress: progress, last: time.Now()}
		written, err := write(counter)
		_ = response.Body.Close()
		if err == nil && response.ContentLength >= 0 && written != response.ContentLength {
			err = fmt.Errorf("received %d of %d bytes", written, response.ContentLength)
		}
		// A pull that broke before any byte was written left nothing behind,
		// so another path may still be tried for this file.
		rememberGoodAddress(original, address)
		return Result{Bytes: written, Address: address, Err: err, NotStarted: err != nil && written == 0}
	}
	return Result{NotStarted: true, Err: fmt.Errorf("could not reach the source device: %s", strings.Join(failures, "; "))}
}

// fetch dials one address and returns a 200 response, or an error.
func fetch(ctx context.Context, address, id string, dialTimeout time.Duration) (*http.Response, error) {
	transport := &http.Transport{
		DisableKeepAlives:     true,
		ResponseHeaderTimeout: 15 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{Timeout: dialTimeout}).DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &idleConn{Conn: conn, idle: DefaultIdleTimeout}, nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+pathPrefix+id, nil)
	if err != nil {
		return nil, err
	}
	response, err := (&http.Client{Transport: transport}).Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 512))
		_ = response.Body.Close()
		return nil, fmt.Errorf("%s %s", response.Status, strings.TrimSpace(string(message)))
	}
	return response, nil
}

// idleConn fails a read that waits longer than idle, so a source that
// vanished mid-transfer does not hang the target forever.
type idleConn struct {
	net.Conn
	idle time.Duration
}

// IdleConn wraps conn so each read resets an idle deadline: a peer (or the
// master) that stalls mid-transfer fails instead of hanging the transfer
// goroutine forever. The agent's master-transfer client uses the same wrap.
func IdleConn(conn net.Conn, idle time.Duration) net.Conn {
	return &idleConn{Conn: conn, idle: idle}
}

func (c *idleConn) Read(p []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.idle))
	return c.Conn.Read(p)
}

// Write resets the write deadline per write, so a peer that stops reading
// mid-transfer fails the write instead of blocking forever.
func (c *idleConn) Write(p []byte) (int, error) {
	_ = c.Conn.SetWriteDeadline(time.Now().Add(c.idle))
	return c.Conn.Write(p)
}

// progressReader forwards a download body and reports the running total
// to progress at most once a second, for the transfers panel. (Not the
// byte-counting reader in httpapi, which only totals a request body.)
type progressReader struct {
	reader   io.Reader
	total    int64
	progress func(int64)
	last     time.Time
}

func (c *progressReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.total += int64(n)
	if c.progress != nil && time.Since(c.last) >= time.Second {
		c.last = time.Now()
		c.progress(c.total)
	}
	return n, err
}
