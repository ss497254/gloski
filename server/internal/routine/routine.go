// Package routine contains the small helpers used by the master's background
// goroutines. SafeWrap keeps one bad task from taking down the whole process.
package routine

import (
	"runtime/debug"

	"github.com/ss497254/gloski/internal/logger"
)

// maxStack is the most stack text one recovered panic adds to a log line.
const maxStack = 8 << 10

// SafeWrap runs fn in the calling goroutine and recovers a panic, logging it
// at error level with a bounded stack. It does not resume fn: whatever that
// task was doing stays undone, and callers that need the task's result must
// still settle their own channels. Use it for long-lived goroutines whose
// death must not kill the master.
func SafeWrap(fn func()) {
	defer func() {
		if recovered := recover(); recovered != nil {
			stack := debug.Stack()
			if len(stack) > maxStack {
				stack = stack[:maxStack]
			}
			logger.Error("recovered panic in background goroutine: %v\n%s", recovered, stack)
		}
	}()
	fn()
}
