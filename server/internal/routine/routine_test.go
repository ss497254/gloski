package routine

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ss497254/gloski/internal/logger"
)

func TestSafeWrapRunsFunction(t *testing.T) {
	called := false
	SafeWrap(func() { called = true })
	if !called {
		t.Fatal("SafeWrap did not run the function")
	}
}

func TestSafeWrapRecoversAndLogsPanic(t *testing.T) {
	var logs bytes.Buffer
	logger.SetSink(&logs)
	defer logger.SetSink(nil)

	called := false
	SafeWrap(func() {
		called = true
		panic("test panic")
	})
	if !called {
		t.Fatal("function did not start")
	}
	text := logs.String()
	if !strings.Contains(text, "recovered panic in background goroutine") ||
		!strings.Contains(text, "test panic") {
		t.Fatalf("panic was not logged: %s", text)
	}
	if len(text) > 1<<20 {
		t.Fatalf("log line is too large: %d bytes", len(text))
	}
}
