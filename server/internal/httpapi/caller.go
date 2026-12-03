package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"github.com/ss497254/gloski/internal/observability"
)

// Caller attributes describe who called the master. They are descriptions,
// never credentials; tokens and passwords are never logged.
func callerAttrs(r *http.Request, route string, bytesIn int64, bytesOut int64) []slog.Attr {
	if observability.IsLean() {
		return nil
	}
	remote := remoteIP(r)
	attrs := []slog.Attr{
		slog.String("ip", remote),
		slog.String("client", capValue(r.Header.Get("X-Gloski-Client"), 64)),
		slog.String("ua", capValue(r.UserAgent(), 200)),
		slog.String("ref", capValue(r.Referer(), 200)),
		slog.String("host", capValue(r.Host, 128)),
		slog.String("query", redactQuery(r.URL.RawQuery)),
		slog.Int64("bytes_in", bytesIn),
		slog.Int64("bytes_out", bytesOut),
	}
	if r.Header.Get("Authorization") == "" && r.Header.Get("X-API-Key") == "" {
		attrs = append(attrs, slog.String("auth", "none"))
	} else {
		attrs = append(attrs, slog.String("auth", authKind(r)))
	}
	// Behind our local reverse proxy every peer is loopback. Only then may a
	// forwarded address or identity header be treated as the real caller.
	if observability.IsFull() {
		attrs = append(attrs, slog.Any("headers", safeHeaders(r)))
	}
	if isLoopback(remote) {
		if client := forwardedIP(r); client != "" {
			attrs = append(attrs, slog.String("client_ip", capValue(client, 64)))
		}
		if user := callerUser(r); user != "" {
			attrs = append(attrs, slog.String("user", capValue(user, 128)))
		}
	}
	return attrs
}

// safeHeaders records allowlisted, non-secret headers at full instrumentation.
func safeHeaders(r *http.Request) map[string]string {
	allowed := []string{
		"Accept", "Content-Type", "Origin", "X-Forwarded-For", "X-Forwarded-Host",
		"X-Forwarded-Proto", "X-Forwarded-User", "X-Real-IP", "Tailscale-User-Login",
		"Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest", "X-Gloski-Client",
	}
	loopback := isLoopback(remoteIP(r))
	proxyOnly := map[string]bool{
		"X-Forwarded-For": true, "X-Forwarded-Host": true, "X-Forwarded-Proto": true,
		"X-Forwarded-User": true, "X-Real-IP": true, "Tailscale-User-Login": true,
	}
	headers := map[string]string{}
	for _, key := range allowed {
		if proxyOnly[key] && !loopback {
			continue
		}
		if value := r.Header.Get(key); value != "" {
			headers[key] = capValue(value, 200)
		}
	}
	return headers
}

func capValue(value string, limit int) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\n", " "))
	value = strings.ReplaceAll(value, "\r", " ")
	if len(value) > limit {
		return value[:limit] + "…"
	}
	return value
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return capValue(r.RemoteAddr, 64)
	}
	return host
}

func isLoopback(ip string) bool {
	if ip == "::1" || ip == "0:0:0:0:0:0:0:1" {
		return true
	}
	parsed := net.ParseIP(ip)
	return parsed != nil && parsed.IsLoopback()
}

func forwardedIP(r *http.Request) string {
	for _, header := range []string{"X-Forwarded-For", "X-Real-IP"} {
		value := r.Header.Get(header)
		if value == "" {
			continue
		}
		first, _, _ := strings.Cut(value, ",")
		return strings.TrimSpace(first)
	}
	return ""
}

func callerUser(r *http.Request) string {
	if value := r.Header.Get("Tailscale-User-Login"); value != "" {
		return value
	}
	if value := r.Header.Get("X-Forwarded-User"); value != "" {
		return value
	}
	if value := r.Header.Get("Remote-User"); value != "" {
		return value
	}
	if username, _, ok := r.BasicAuth(); ok {
		return username
	}
	return ""
}

func authKind(r *http.Request) string {
	if r.Header.Get("X-API-Key") != "" {
		return "api_key"
	}
	auth := strings.ToLower(strings.TrimSpace(r.Header.Get("Authorization")))
	if strings.HasPrefix(auth, "bearer ") {
		return "bearer"
	}
	if strings.HasPrefix(auth, "basic ") {
		return "basic"
	}
	if auth != "" {
		return "authorization"
	}
	return "none"
}

var sensitiveQueryKeys = []string{"token", "api_key", "key", "secret", "password", "join_token"}

func redactQuery(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "&")
	for i, part := range parts {
		key, value, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		lower := strings.ToLower(key)
		for _, word := range sensitiveQueryKeys {
			if strings.Contains(lower, word) {
				parts[i] = key + "=[redacted]"
				break
			}
		}
		if value == "" {
			parts[i] = key
		}
	}
	return capValue(strings.Join(parts, "&"), 512)
}

// errorFromBody returns the plain error message in a JSON error response, if
// there is one. It never returns the whole body: that belongs in "res".
func errorFromBody(body []byte) string {
	var value struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &value) == nil {
		return capValue(value.Error, 300)
	}
	return ""
}

type countingReader struct {
	source io.ReadCloser
	count  *int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.source.Read(p)
	*c.count += int64(n)
	return n, err
}

func (c countingReader) Close() error { return c.source.Close() }
