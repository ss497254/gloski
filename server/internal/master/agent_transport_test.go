package master

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/tailnet"
)

func stubInterfaces(t *testing.T, names []string, addrs map[string][]net.Addr) {
	t.Helper()
	oldList, oldLookup, oldAddrs := localInterfaces, lookupInterface, interfaceAddresses
	t.Cleanup(func() {
		localInterfaces, lookupInterface, interfaceAddresses = oldList, oldLookup, oldAddrs
	})
	ifaces := make([]net.Interface, 0, len(names))
	for _, name := range names {
		ifaces = append(ifaces, net.Interface{Name: name})
	}
	localInterfaces = func() ([]net.Interface, error) { return ifaces, nil }
	lookupInterface = func(name string) (*net.Interface, error) {
		for i := range ifaces {
			if ifaces[i].Name == name {
				return &ifaces[i], nil
			}
		}
		return nil, errors.New("interface not found")
	}
	interfaceAddresses = func(i *net.Interface) ([]net.Addr, error) { return addrs[i.Name], nil }
}

func ipAddr(value string) net.Addr {
	return &net.IPAddr{IP: net.ParseIP(value)}
}

func TestLocalAgentAddresses(t *testing.T) {
	stubInterfaces(t, []string{"eth0", "lo", "tailscale0"}, map[string][]net.Addr{
		"eth0":       {ipAddr("10.0.0.4"), ipAddr("fe80::1")},
		"lo":         {ipAddr("127.0.0.1"), ipAddr("::1")},
		"tailscale0": {ipAddr("100.100.35.12"), ipAddr("10.0.0.4")},
	})
	got, err := localAgentAddresses()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.0.0.4", "100.100.35.12", "127.0.0.1", "::1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("addresses = %v, want %v", got, want)
	}
}

func TestAgentAddressesToBind(t *testing.T) {
	got := agentAddressesToBind([]string{"10.0.0.4", "100.100.35.12", "127.0.0.1"}, []string{"10.0.0.4", "172.17.0.1"})
	want := []string{"100.100.35.12", "127.0.0.1"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("addresses to bind = %v, want %v", got, want)
	}
}

func TestAgentGRPCURLRule(t *testing.T) {
	t.Run("explicit URL wins", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("100.100.35.12")},
		})
		srv := httptest.NewServer(tailnetStatusHandler("myvm.ts.net."))
		defer srv.Close()
		tw := &Tower{
			cfg: &config.Config{Master: config.MasterConfig{
				AgentGRPCURL: "http://gloski.example:9999/",
			}},
			tailnetClient: tailnet.New(srv.URL),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://gloski.example:9999" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})

	t.Run("tailscale interface present uses DNS name", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("100.100.35.12")},
		})
		srv := httptest.NewServer(tailnetStatusHandler("myvm.ts.net."))
		defer srv.Close()
		tw := &Tower{
			cfg:           &config.Config{},
			tailnetClient: tailnet.New(srv.URL),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://myvm.ts.net:9090" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})

	t.Run("tailnet API unavailable falls back to interface IPv4", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("100.100.35.12")},
		})
		tw := &Tower{
			cfg:           &config.Config{},
			tailnetClient: tailnet.New("/no/such/tailscaled.sock"),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://100.100.35.12:9090" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})

	t.Run("no tailscale interface uses explicit URL", func(t *testing.T) {
		stubInterfaces(t, []string{"eth0"}, map[string][]net.Addr{
			"eth0": {ipAddr("10.0.0.4")},
		})
		tw := &Tower{
			cfg:           &config.Config{Master: config.MasterConfig{AgentGRPCURL: "http://10.0.0.4:9090"}},
			tailnetClient: tailnet.New("/no/such/tailscaled.sock"),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://10.0.0.4:9090" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})

	t.Run("nothing configured is refused", func(t *testing.T) {
		stubInterfaces(t, []string{"eth0"}, map[string][]net.Addr{
			"eth0": {ipAddr("10.0.0.4")},
		})
		tw := &Tower{cfg: &config.Config{}, tailnetClient: tailnet.New("/no/such/tailscaled.sock")}
		if got, err := tw.agentGRPCURL(); err == nil {
			t.Fatalf("expected refusal, got %q", got)
		}
	})

	t.Run("loopback tailnet host is refused", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("127.0.0.1")},
		})
		tw := &Tower{
			cfg:           &config.Config{},
			tailnetClient: tailnet.New("/no/such/tailscaled.sock"),
		}
		if got, err := tw.agentGRPCURL(); err == nil {
			t.Fatalf("expected refusal, got %q", got)
		}
	})

	t.Run("localhost tailnet DNS name falls back to interface IPv4", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("100.100.35.12")},
		})
		srv := httptest.NewServer(tailnetStatusHandler("localhost."))
		defer srv.Close()
		tw := &Tower{
			cfg:           &config.Config{},
			tailnetClient: tailnet.New(srv.URL),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://100.100.35.12:9090" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})

	t.Run("custom port is used", func(t *testing.T) {
		stubInterfaces(t, []string{"tailscale0"}, map[string][]net.Addr{
			"tailscale0": {ipAddr("100.100.35.12")},
		})
		srv := httptest.NewServer(tailnetStatusHandler("myvm.ts.net."))
		defer srv.Close()
		tw := &Tower{
			cfg:           &config.Config{Master: config.MasterConfig{AgentGRPCPort: 19090}},
			tailnetClient: tailnet.New(srv.URL),
		}
		got, err := tw.agentGRPCURL()
		if err != nil || got != "http://myvm.ts.net:19090" {
			t.Fatalf("url = %q, err = %v", got, err)
		}
	})
}

func TestUsableRemoteHost(t *testing.T) {
	for _, bad := range []string{"", "0.0.0.0", "::", "127.0.0.1", "::1", "localhost", "LOCALHOST", "app.localhost"} {
		if usableRemoteHost(bad) {
			t.Errorf("usableRemoteHost(%q) = true, want false", bad)
		}
	}
	for _, good := range []string{"10.0.0.4", "100.100.35.12", "myvm.ts.net"} {
		if !usableRemoteHost(good) {
			t.Errorf("usableRemoteHost(%q) = false, want true", good)
		}
	}
}

func tailnetStatusHandler(dnsName string) *testStatusHandler {
	return &testStatusHandler{dnsName: dnsName}
}

type testStatusHandler struct{ dnsName string }

func (h *testStatusHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte(`{"BackendState":"Running","Self":{"HostName":"myvm","DNSName":"` + h.dnsName + `","TailscaleIPs":["100.100.35.12"]}}`))
}
