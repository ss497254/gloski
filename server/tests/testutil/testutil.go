// Package testutil holds the helpers shared by the black-box tests under
// server/tests: building an HTTP request against a handler and asserting on
// the response. Package-local tests use their own helpers instead.
package testutil

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// HTTPRequest describes one test HTTP call to MakeRequest. Its Body is
// JSON-marshalled unless it is already a string or []byte.
type HTTPRequest struct {
	Method  string
	Path    string
	Body    any
	Headers map[string]string
}

// MakeRequest executes req against handler and returns the recorder.
func MakeRequest(t *testing.T, handler http.Handler, req HTTPRequest) *httptest.ResponseRecorder {
	t.Helper()

	var body io.Reader
	if req.Body != nil {
		switch v := req.Body.(type) {
		case string:
			body = bytes.NewBufferString(v)
		case []byte:
			body = bytes.NewBuffer(v)
		default:
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatalf("failed to marshal request body: %v", err)
			}
			body = bytes.NewBuffer(data)
		}
	}

	r := httptest.NewRequest(req.Method, req.Path, body)

	if req.Body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	for key, value := range req.Headers {
		r.Header.Set(key, value)
	}

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}

// AssertStatus fails the test unless got == want.
func AssertStatus(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Errorf("status code = %d, want %d", got, want)
	}
}
