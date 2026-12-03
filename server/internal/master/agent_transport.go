package master

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/tailnet"
)

const (
	agentHealthInterval = 5 * time.Second
	agentUnhealthyLimit = 20 * time.Second
	agentMaxBackoff     = 30 * time.Second
	agentShutdownWait   = 3 * time.Second
	// localAgentStopWait gives the local agent time to stop its jobs (its own
	// budget is 9 s) before it is killed and leaves them orphaned.
	localAgentStopWait = 10 * time.Second
	agentKillWait      = 2 * time.Second
	agentFinalWait     = localAgentStopWait + agentKillWait + time.Second
	agentAddressRetry  = 15 * time.Second
)

// The interface lookups are variables so tests can exercise the advertise rule
// without creating a real tailscale0 interface on the machine running them.
var (
	localInterfaces    = net.Interfaces
	lookupInterface    = net.InterfaceByName
	interfaceAddresses = func(i *net.Interface) ([]net.Addr, error) { return i.Addrs() }
)

func (t *Tower) startAgentTransport(cfg *config.Config) {
	t.agentSocketPath = filepath.Join(cfg.DataDir, "agent.sock")
	if err := os.MkdirAll(filepath.Dir(t.agentSocketPath), 0700); err != nil {
		logger.Error("Failed to create data dir for agent socket %s: %v", t.agentSocketPath, err)
		t.agentSocketPath = ""
		return
	}
	// Never remove a socket another (live) master is serving: that leaves its
	// agents dialing a dead path with "connection refused". Only clear a stale
	// file that nothing is listening on.
	if _, err := os.Stat(t.agentSocketPath); err == nil {
		conn, derr := net.DialTimeout("unix", t.agentSocketPath, 2*time.Second)
		if derr == nil {
			_ = conn.Close()
			logger.Error("Agent socket %s is already in use by another master; leaving it alone", t.agentSocketPath)
			t.agentSocketPath = ""
			return
		}
		_ = os.Remove(t.agentSocketPath)
	}

	if listener, err := net.Listen("unix", t.agentSocketPath); err == nil {
		// Only the master's own user may reach the local agent socket.
		_ = os.Chmod(t.agentSocketPath, 0600)
		// The socket carries gRPC and the HTTP file transfers the local agent
		// makes, just like the TCP agent port.
		grpcSide, httpSide := splitListener(listener)
		t.serveGRPC(grpcSide, "unix://"+t.agentSocketPath)
		t.serveAgentHTTP(httpSide)
	} else {
		logger.Error("Failed to listen on agent socket %s: %v", t.agentSocketPath, err)
		t.agentSocketPath = ""
	}

	port := cfg.Master.AgentGRPCPort
	if port <= 0 {
		port = 9090
	}

	// Bind every local address. Which addresses exist is a fact about this
	// machine, not a config choice: a device may reach us over Tailscale, a
	// LAN address or a bridge, and we cannot know which one works for it.
	if len(t.bindAgentAddresses(port)) == 0 {
		logger.Error("No local address could bind the agent gRPC port %d; remote agents cannot connect", port)
	}
	// An interface can appear after startup (Tailscale is the common case).
	// Keep looking so an advertised address always has a listener behind it.
	go routine.SafeWrap(func() {
		ticker := time.NewTicker(agentAddressRetry)
		defer ticker.Stop()
		for {
			select {
			case <-t.stop:
				return
			case <-ticker.C:
				t.bindAgentAddresses(port)
			}
		}
	})
}

// warnOnce logs a recurring background problem once per process. The bind
// loop runs every 15 seconds, so repeating the same failure would bury the log.
func (t *Tower) warnOnce(key, format string, args ...any) {
	t.warnMu.Lock()
	if t.warnedOn == nil {
		t.warnedOn = make(map[string]bool)
	}
	if t.warnedOn[key] {
		t.warnMu.Unlock()
		return
	}
	t.warnedOn[key] = true
	t.warnMu.Unlock()
	logger.Warn(format, args...)
}

// bindAgentAddresses binds any local address that does not have a listener
// yet and returns the newly bound ones. Rebinding is safe and idempotent.
func (t *Tower) bindAgentAddresses(port int) []string {
	addrs, err := localAgentAddresses()
	if err != nil {
		t.warnOnce("agent-bind-list:"+err.Error(), "Could not list local addresses for the agent port: %v", err)
		return nil
	}
	t.listenersMu.Lock()
	already := append([]string(nil), t.agentBoundAddrs...)
	t.listenersMu.Unlock()
	// agentBoundAddrs is deliberately not pruned when an address disappears:
	// its listener stays bound and resumes when the address returns, so a
	// rebind attempt would only fail as a duplicate.
	fresh := agentAddressesToBind(addrs, already)
	bound := make([]string, 0, len(fresh))
	for _, addr := range fresh {
		if t.listenAgentTCP(addr, port) {
			bound = append(bound, addr)
		}
	}
	if len(bound) > 0 {
		t.listenersMu.Lock()
		t.agentBoundAddrs = append(t.agentBoundAddrs, bound...)
		t.listenersMu.Unlock()
		for _, addr := range bound {
			logger.Info("Agent gRPC bound to a new local address %s", addr)
		}
	}
	return bound
}

// agentAddressesToBind is the set difference, kept separate for tests.
func agentAddressesToBind(all, bound []string) []string {
	known := make(map[string]bool, len(bound))
	for _, addr := range bound {
		known[addr] = true
	}
	fresh := []string{}
	for _, addr := range all {
		if !known[addr] {
			fresh = append(fresh, addr)
		}
	}
	return fresh
}

// localAgentAddresses returns every usable local unicast address, in a stable
// order. Unspecified and link-local addresses cannot be dialled by a device.
func localAgentAddresses() ([]string, error) {
	interfaces, err := localInterfaces()
	if err != nil {
		return nil, err
	}
	sort.Slice(interfaces, func(i, j int) bool { return interfaces[i].Name < interfaces[j].Name })
	seen := make(map[string]bool)
	addresses := []string{}
	for i := range interfaces {
		addrs, err := interfaceAddresses(&interfaces[i])
		if err != nil {
			logger.Warn("Could not read addresses on interface %s: %v", interfaces[i].Name, err)
			continue
		}
		for _, addr := range addrs {
			ip := ipFromAddr(addr)
			if ip == nil || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
				continue
			}
			if seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			addresses = append(addresses, ip.String())
		}
	}
	sort.Strings(addresses)
	return addresses, nil
}

func ipFromAddr(addr net.Addr) net.IP {
	switch value := addr.(type) {
	case *net.IPNet:
		return value.IP
	case *net.IPAddr:
		return value.IP
	default:
		return nil
	}
}

func (t *Tower) listenAgentTCP(host string, port int) bool {
	address := net.JoinHostPort(host, strconv.Itoa(port))
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.warnOnce("agent-bind:"+address, "Remote agent gRPC unavailable on %s: %v", address, err)
		return false
	}
	grpcSide, httpSide := splitListener(listener)
	t.serveGRPC(grpcSide, address)
	t.serveAgentHTTP(httpSide)
	return true
}

// serveAgentHTTP serves plain HTTP on an agent listener. Agents use it for the
// install script and to move file contents.
func (t *Tower) serveAgentHTTP(listener net.Listener) {
	go routine.SafeWrap(func() {
		server := &http.Server{Handler: t.agentHTTPHandler(), ReadHeaderTimeout: 10 * time.Second}
		_ = server.Serve(listener)
	})
}

func (t *Tower) serveGRPC(listener net.Listener, label string) {
	t.listenersMu.Lock()
	t.listeners = append(t.listeners, listener)
	t.listenersMu.Unlock()
	go routine.SafeWrap(func() {
		if err := t.agentGRPCServer.Serve(listener); err != nil {
			logger.Warn("Agent gRPC server %s stopped: %v", label, err)
		}
	})
	logger.Info("Agent gRPC listening on %s", label)
}

// agentGRPCURL returns the address remote agents should dial. The rule is
// fixed and never depends on which addresses bound or on whether a tailnet API
// call happened to succeed at startup: an explicit URL, or Tailscale when the
// interface exists. A wrong address in a remote agent's config leaves that
// device unable to connect with no plain reason, so we refuse to guess.
func (t *Tower) agentGRPCURL() (string, error) {
	if override := t.currentAgentGRPCURL(); override != "" {
		return strings.TrimRight(override, "/"), nil
	}
	host := t.tailnetAdvertiseHost()
	if !usableRemoteHost(host) {
		return "", errcode.New(errcode.DeployNoMasterURL, "no master address for remote agents: start Tailscale or set agent_grpc_url")
	}
	port := t.cfg.Master.AgentGRPCPort
	if port <= 0 {
		port = 9090
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, strconv.Itoa(port))), nil
}

func usableRemoteHost(host string) bool {
	if host == "" || host == "0.0.0.0" || host == "::" {
		return false
	}
	// A remote agent dialing its own loopback can never reach the master.
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return false
	}
	return true
}

// tailnetAdvertiseHost is chosen by the presence of the tailscale0 interface,
// not by whether the tailnet API was reachable when the master started. The
// DNS name is preferred; the interface's own IPv4 address is the fallback.
func (t *Tower) tailnetAdvertiseHost() string {
	iface, err := lookupInterface("tailscale0")
	if err != nil || iface == nil {
		return ""
	}
	addrs, err := interfaceAddresses(iface)
	if err != nil {
		return ""
	}
	ipv4 := ""
	for _, addr := range addrs {
		ip := ipFromAddr(addr)
		if ip == nil || !usableRemoteHost(ip.String()) || ip.IsLinkLocalUnicast() {
			continue
		}
		if ip.To4() != nil && ipv4 == "" {
			ipv4 = ip.String()
		}
	}
	if ipv4 == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if self, err := t.tailnetClient.Self(ctx); err == nil {
		if name := tailnet.CleanDNSName(self.DNSName); usableRemoteHost(name) {
			return name
		}
	}
	return ipv4
}
