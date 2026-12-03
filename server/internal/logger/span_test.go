package logger

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

func TestSpanLinksToTraceAndParent(t *testing.T) {
	var logs bytes.Buffer
	SetSink(&logs)
	defer SetSink(nil)

	ctx := WithTrace(context.Background(), "trace-1")
	ctx, outer := StartSpan(ctx, "outer", 0)
	ctx, inner := StartSpan(ctx, "inner", 0)
	inner.Attr("device", "dev-1")
	inner.End(nil)
	outer.End(errors.New("outer failed"))

	text := logs.String()
	for _, want := range []string{`"msg":"span"`, `"op":"inner"`, `"op":"outer"`, `"trace":"trace-1"`, `"device":"dev-1"`, `"error":"outer failed"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("span log missing %q: %s", want, text)
		}
	}
	if SpanID(ctx) == "" {
		t.Fatal("span ID was not carried in the context")
	}
}
