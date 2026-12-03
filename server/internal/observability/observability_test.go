package observability

import "testing"

func TestSetValidates(t *testing.T) {
	Set("nonsense")
	if Level() != Full {
		t.Fatalf("invalid level changed the level to %q", Level())
	}
	Set(Normal)
	if Level() != Normal || IsFull() || IsLean() || BodyCap() != QuietBodyCap {
		t.Fatalf("normal level is wrong: %+v", map[string]any{"level": Level(), "cap": BodyCap()})
	}
	Set(Full)
	if !IsFull() || BodyCap() != FullBodyCap || LogLevel() != "debug" {
		t.Fatalf("full level is wrong: %+v", map[string]any{"level": Level(), "cap": BodyCap()})
	}
	Set(Lean)
	if !IsLean() || LogLevel() != "info" {
		t.Fatalf("lean level is wrong: %s", Level())
	}
	Set(Full)
}
