package agent

import (
	"context"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/logger"
)

// An agent lives only while it can reach the master. Everything it starts is
// its own child: when the master has been unreachable for longer than the
// grace period, the agent stops every job and terminal and exits. The master
// is the only brain; it reinstalls the agent over SSH and restarts services.
const (
	// defaultMasterGrace applies until the master sends its own value, so an
	// agent that never reaches the master also exits.
	defaultMasterGrace = 5 * time.Minute
	// stopCommandTimeout bounds a service's own stop command on a normal
	// cancel from the master.
	stopCommandTimeout = 10 * time.Second
	// exitStopCommandTimeout is shorter: an agent being replaced is killed by
	// the install script 10 s after SIGTERM, and its jobs must be gone first.
	exitStopCommandTimeout = 3 * time.Second
	// exitStopBudget is how long the agent waits for its jobs to stop before
	// it kills whatever is left.
	exitStopBudget = 9 * time.Second
	// masterCheckInterval is the longest the watchdog sleeps, so a shorter
	// grace pushed by the master takes effect promptly.
	masterCheckInterval = time.Second
)

// setMasterGrace applies the grace period sent by the master. Zero or less
// keeps the current value.
func (w *Runtime) setMasterGrace(sec int32) {
	if sec <= 0 {
		return
	}
	grace := time.Duration(sec) * time.Second
	if previous := time.Duration(w.masterGrace.Swap(int64(grace))); previous != grace {
		logger.Info("Master grace period is %s", grace)
	}
}

func (w *Runtime) currentMasterGrace() time.Duration {
	if grace := time.Duration(w.masterGrace.Load()); grace > 0 {
		return grace
	}
	return defaultMasterGrace
}

// masterReached stops the grace clock; it runs once registration succeeds.
func (w *Runtime) masterReached() {
	w.lostMu.Lock()
	w.lostSince = time.Time{}
	w.lostMu.Unlock()
}

// masterLost starts the grace clock unless it is already running, so failed
// reconnect attempts do not extend it.
func (w *Runtime) masterLost() {
	w.lostMu.Lock()
	if w.lostSince.IsZero() {
		w.lostSince = time.Now()
	}
	w.lostMu.Unlock()
}

// watchMaster ends the agent once the master has been unreachable for longer
// than the grace period. It returns when ctx ends.
func (w *Runtime) watchMaster(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		wait := masterCheckInterval
		w.lostMu.Lock()
		since := w.lostSince
		w.lostMu.Unlock()
		if !since.IsZero() {
			grace := w.currentMasterGrace()
			left := grace - time.Since(since)
			if left <= 0 {
				w.graceExpired.Store(true)
				logger.Warn("Master unreachable for longer than %s; stopping all jobs and terminals and exiting", grace)
				w.shutdown()
				return
			}
			if left < wait {
				wait = left
			}
		}
		timer.Reset(wait)
	}
}

// stopEverything ends every job and terminal the agent started. It is the
// single exit path: grace expiry, a signal, a Shutdown from the master and a
// refused build all come through here, so nothing outlives the agent.
func (w *Runtime) stopEverything() {
	w.mu.Lock()
	terms := make([]*PTYSession, 0, len(w.terms))
	for id, session := range w.terms {
		terms = append(terms, session)
		delete(w.terms, id)
	}
	running := make([]*job, 0, len(w.jobs))
	for _, j := range w.jobs {
		select {
		case <-j.done:
		default:
			running = append(running, j)
		}
	}
	w.mu.Unlock()

	for _, session := range terms {
		session.close()
	}
	if len(running) == 0 {
		return
	}
	logger.Info("Stopping %d job(s) before exit", len(running))

	var wg sync.WaitGroup
	for _, j := range running {
		wg.Add(1)
		go func(j *job) {
			defer wg.Done()
			if j.stopCommand != "" {
				w.runStopCommand(j.stopCommand, j.cwd, exitStopCommandTimeout)
			}
			j.cancel()
			<-j.done
		}(j)
	}
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return
	case <-time.After(exitStopBudget):
	}
	// Whatever ignored SIGTERM this long is killed with its process group.
	for _, j := range running {
		select {
		case <-j.done:
			continue
		default:
		}
		j.mu.Lock()
		pid := j.pid
		j.mu.Unlock()
		if pid > 0 {
			logger.Warn("Killing job %s (pid %d): it did not stop in time", j.id, pid)
			_ = syscall.Kill(-pid, syscall.SIGKILL)
		}
	}
}

// runStopCommand runs a service's graceful stop command, bounded by timeout.
func (w *Runtime) runStopCommand(stopCmd, cwd string, timeout time.Duration) {
	shell := w.cfg.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-c", stopCmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	if err := cmd.Run(); err != nil {
		logger.Warn("Stop command failed: %v", err)
	}
}
