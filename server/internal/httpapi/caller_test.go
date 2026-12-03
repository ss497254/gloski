package httpapi

import (
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedactQueryKeepsOrdinaryValues(t *testing.T) {
	got := redactQuery("q=cpu&token=abc&api_key=xyz&path=/tmp")
	for _, want := range []string{"q=cpu", "token=[redacted]", "api_key=[redacted]", "path=/tmp"} {
		if !strings.Contains(got, want) {
			t.Fatalf("redactQuery() = %q, missing %q", got, want)
		}
	}
	for _, hidden := range []string{"abc", "xyz"} {
		if strings.Contains(got, hidden) {
			t.Fatalf("redactQuery() leaked %q: %s", hidden, got)
		}
	}
}

func TestCallerAttrsTrustForwardedHeadersOnlyFromLoopback(t *testing.T) {
	request := httptest.NewRequest("GET", "/api/devices", nil)
	request.RemoteAddr = "10.0.0.5:1234"
	request.Header.Set("X-Forwarded-For", "192.168.1.2")
	request.Header.Set("Tailscale-User-Login", "alice@example.com")
	attrs := callerAttrs(request, "GET /api/devices", 0, 10)
	text := attrsText(attrs)
	if strings.Contains(text, "192.168.1.2") || strings.Contains(text, "alice@example.com") {
		t.Fatalf("forwarded identity trusted from a non-loopback peer: %s", text)
	}
	if !strings.Contains(text, "10.0.0.5") {
		t.Fatalf("direct IP missing: %s", text)
	}

	request.RemoteAddr = "127.0.0.1:1234"
	attrs = callerAttrs(request, "GET /api/devices", 0, 10)
	text = attrsText(attrs)
	if !strings.Contains(text, "192.168.1.2") || !strings.Contains(text, "alice@example.com") {
		t.Fatalf("forwarded identity not trusted from loopback: %s", text)
	}
}

func TestErrorFromBody(t *testing.T) {
	if got := errorFromBody([]byte(`{"success":false,"error":"agent is offline"}`)); got != "agent is offline" {
		t.Fatalf("errorFromBody() = %q", got)
	}
	if got := errorFromBody([]byte(`{"success":true,"data":{}}`)); got != "" {
		t.Fatalf("errorFromBody() = %q, want empty", got)
	}
}

func attrsText(attrs []slog.Attr) string {
	parts := make([]string, 0, len(attrs))
	for _, attr := range attrs {
		parts = append(parts, attr.Key+"="+attr.Value.String())
	}
	return strings.Join(parts, " ")
}
