// Package observability holds the one switch that controls how much detail
// Gloski records. During the early life of the product the default is "full":
// broad logs, spans and metrics. Later it can be turned down without a code
// change, and a temporary capture can boost it back for an investigation.
package observability

import (
	"strings"
	"sync/atomic"
)

const (
	Full   = "full"
	Normal = "normal"
	Lean   = "lean"

	// FullBodyCap is the bounded JSON body capture used at "full".
	FullBodyCap = 16 << 10
	// QuietBodyCap is the normal cap.
	QuietBodyCap = 4 << 10
)

var current atomic.Value

func init() { current.Store(Full) }

// Valid reports whether lvl is a supported level.
func Valid(lvl string) bool {
	switch strings.ToLower(strings.TrimSpace(lvl)) {
	case Full, Normal, Lean:
		return true
	default:
		return false
	}
}

// Set changes the process-wide level. Invalid values are ignored.
func Set(lvl string) {
	lvl = strings.ToLower(strings.TrimSpace(lvl))
	if Valid(lvl) {
		current.Store(lvl)
	}
}

// Level returns the current level.
func Level() string {
	value, _ := current.Load().(string)
	if value == "" {
		return Full
	}
	return value
}

// IsFull reports whether broad capture is active.
func IsFull() bool { return Level() == Full }

// IsLean reports whether spans and caller capture are off.
func IsLean() bool { return Level() == Lean }

// BodyCap returns the bounded JSON body capture size for the current level.
func BodyCap() int {
	if IsFull() {
		return FullBodyCap
	}
	return QuietBodyCap
}

// LogLevel is the slog level implied by the current level. "normal" and
// "lean" keep actions at info and reads at debug; "full" enables debug.
func LogLevel() string {
	if IsFull() {
		return "debug"
	}
	return "info"
}
