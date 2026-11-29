package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

const (
	defaultServiceDir    = "/tmp/gloski-services"
	maxDetachedLogBytes  = 10 << 20 // cap per-service log before rotating
	tailPollInterval     = 150 * time.Millisecond
	adoptedPollInterval  = 500 * time.Millisecond
	stopCommandTimeout   = 10 * time.Second
	defaultGraceDuration = 60 * time.Second
	detachedExitFile     = "exit.json"
)

type detachedMeta struct {
	ID                 string `json:"id"`
	PID                int    `json:"pid"`
	PGID               int    `json:"pgid"`
	StartTime          uint64 `json:"start_time"`
	Command            string `json:"command"`
	CWD                string `json:"cwd,omitempty"`
	StopCommand        string `json:"stop_command,omitempty"`
	OnDisconnect       string `json:"on_disconnect,omitempty"`
	DisconnectGraceSec int    `json:"disconnect_grace_sec,omitempty"`
	TimeoutSec         int64  `json:"timeout_sec,omitempty"`
	DeadlineUnix       int64  `json:"deadline_unix,omitempty"`
	LastSeq            uint64 `json:"last_seq"`
	SentOffset         int64  `json:"sent_offset"`
}

// detachedExit is written by the process that owns a detached job, so a new
// agent can report the real result of a job that finished while it was down.
type detachedExit struct {
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
}

func (w *Runtime) servicesRoot() string {
	if w.serviceDir != "" {
		return w.serviceDir
	}
	return defaultServiceDir
}

func (w *Runtime) serviceDirFor(id string) string {
	return filepath.Join(w.servicesRoot(), id)
}

func (w *Runtime) removeServiceDir(id string) {
	if id == "" {
		return
	}
	_ = os.RemoveAll(filepath.Join(w.servicesRoot(), id))
	w.pruneEmptyServiceRoots()
}

func (w *Runtime) removeAllServiceDirs() {
	_ = os.RemoveAll(w.servicesRoot())
}

func (w *Runtime) pruneEmptyServiceRoots() {
	_ = os.Remove(w.servicesRoot())
}

func (w *Runtime) startDetachedJob(id string, request *agentv1.RunJob) {
	dir := w.serviceDirFor(id)
	if err := os.MkdirAll(dir, 0755); err != nil {
		w.reportImmediateJobFailure(id, err)
		return
	}
	logPath := filepath.Join(dir, "output.log")
	metaPath := filepath.Join(dir, "meta.json")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		w.removeServiceDir(id)
		w.reportImmediateJobFailure(id, err)
		return
	}

	shell := w.cfg.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell, "-c", request.GetCommand())
	cwd := strings.TrimSpace(request.GetCwd())
	if cwd != "" {
		cmd.Dir = cwd
	}
	if env := buildJobEnv(request.GetEnv()); len(env) > 0 {
		cmd.Env = env
	}
	// Setsid creates a new session and process group (pgid == pid), detaching
	// the service from the agent process tree so agent restarts leave it alive.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		w.removeServiceDir(id)
		w.reportImmediateJobFailure(id, err)
		return
	}
	// The child now holds the file descriptor; close our copy so log rotation
	// or agent exits do not keep stale descriptors open.
	_ = logFile.Close()

	pid := cmd.Process.Pid
	startTime, _ := processStartTime(pid)
	timeoutSec := int64(request.GetTimeoutSec())
	deadlineUnix := int64(0)
	if timeoutSec > 0 {
		deadlineUnix = time.Now().Add(time.Duration(timeoutSec) * time.Second).Unix()
	}
	tailStop := make(chan struct{})
	j := &job{
		id:                 id,
		cancel:             func() {},
		done:               make(chan struct{}),
		pid:                pid,
		startTime:          startTime,
		detached:           true,
		cwd:                cwd,
		stopCommand:        strings.TrimSpace(request.GetStopCommand()),
		onDisconnect:       strings.TrimSpace(request.GetOnDisconnect()),
		disconnectGraceSec: int(request.GetDisconnectGraceSec()),
		timeoutSec:         timeoutSec,
		deadlineUnix:       deadlineUnix,
		logPath:            logPath,
		metaPath:           metaPath,
		serviceRoot:        w.servicesRoot(),
		tailStop:           tailStop,
	}

	w.mu.Lock()
	if _, exists := w.jobs[id]; exists {
		w.mu.Unlock()
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_, _ = cmd.Process.Wait()
		w.removeServiceDir(id)
		return
	}
	w.jobs[id] = j
	w.mu.Unlock()

	writeDetachedMeta(j, request.GetCommand())
	_ = w.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload: &agentv1.AgentMessage_JobStarted{
			JobStarted: &agentv1.JobStarted{Pid: int32(pid), Detached: true},
		},
	})

	tailDone := make(chan struct{})
	go func() {
		defer close(tailDone)
		w.tailDetachedLog(j, tailStop)
	}()

	go func() {
		var timedOut atomic.Bool
		var timerMu sync.Mutex
		var exited bool
		var timeoutTimer, killTimer *time.Timer
		if j.deadlineUnix > 0 {
			timeoutTimer = time.AfterFunc(time.Until(time.Unix(j.deadlineUnix, 0)), func() {
				timerMu.Lock()
				if exited {
					timerMu.Unlock()
					return
				}
				timedOut.Store(true)
				_ = syscall.Kill(-pid, syscall.SIGTERM)
				killTimer = time.AfterFunc(jobStopGrace, func() {
					_ = syscall.Kill(-pid, syscall.SIGKILL)
				})
				timerMu.Unlock()
			})
		}
		err := cmd.Wait()
		timerMu.Lock()
		exited = true
		if timeoutTimer != nil {
			timeoutTimer.Stop()
		}
		// Keep killTimer armed if the job timed out and descendants in -pid
		// survived the shell exiting; otherwise stop it now.
		if killTimer != nil && (!timedOut.Load() || syscall.Kill(-pid, 0) != nil) {
			killTimer.Stop()
		}
		timerMu.Unlock()
		j.stopTailing()
		<-tailDone
		close(j.done)

		code, msg := exitStatusFromWait(err, cmd.ProcessState)
		if timedOut.Load() {
			code = -1
			msg = fmt.Sprintf("timed out after %ds", j.timeoutSec)
		}
		// Persist before reporting: if the agent dies just after sending its
		// result, an adopting agent can still recover the real exit status.
		writeDetachedExit(j, code, msg)
		w.finishJob(j, code, msg)
	}()
}

func (w *Runtime) reportImmediateJobFailure(id string, err error) {
	_ = w.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload: &agentv1.AgentMessage_JobResult{
			JobResult: &agentv1.JobResult{ExitCode: -1, Error: err.Error()},
		},
	})
}

func exitStatusFromWait(err error, state *os.ProcessState) (int, string) {
	if err == nil {
		if state != nil {
			return state.ExitCode(), ""
		}
		return 0, ""
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), err.Error()
	}
	return -1, err.Error()
}

func (w *Runtime) tailDetachedLog(j *job, stop <-chan struct{}) {
	ticker := time.NewTicker(tailPollInterval)
	defer ticker.Stop()

	for {
		w.drainDetachedLog(j)
		select {
		case <-stop:
			w.drainDetachedLog(j)
			return
		case <-ticker.C:
		}
	}
}

func (w *Runtime) drainDetachedLog(j *job) {
	info, err := os.Stat(j.logPath)
	if err != nil {
		return
	}

	j.mu.Lock()
	offset := j.sentOffset
	j.mu.Unlock()

	if info.Size() < offset {
		offset = 0
	}
	if info.Size() == offset {
		return
	}

	file, err := os.Open(j.logPath)
	if err != nil {
		return
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return
	}

	buf := make([]byte, 32*1024)
	appended := false
	for {
		n, readErr := file.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			offset += int64(n)
			w.appendDetachedChunk(j, chunk, offset, false)
			appended = true
		}
		if readErr != nil {
			break
		}
	}
	_ = file.Close()
	if appended {
		writeDetachedMeta(j, "")
	}

	if info.Size() > maxDetachedLogBytes {
		if truncErr := os.Truncate(j.logPath, 0); truncErr == nil {
			j.mu.Lock()
			j.sentOffset = 0
			j.mu.Unlock()
			w.appendDetachedChunk(j, []byte("\n[gloski: device log rotated after 10 MB]\n"), 0, true)
		}
	}
}

func (w *Runtime) appendDetachedChunk(j *job, chunk []byte, nextOffset int64, persist bool) {
	j.mu.Lock()
	j.lastSeq++
	j.chunks = append(j.chunks, outputChunk{seq: j.lastSeq, data: chunk})
	j.size += len(chunk)
	for j.size > jobReplayBytes && len(j.chunks) > 1 {
		j.size -= len(j.chunks[0].data)
		j.chunks[0].data = nil
		j.chunks = j.chunks[1:]
	}
	j.sentOffset = nextOffset
	meta := detachedMetaSnapshot(j)
	w.flushLocked(j)
	j.mu.Unlock()

	if persist {
		writeMetaJSON(j.metaPath, meta)
	}
}

func writeDetachedMeta(j *job, command string) {
	j.mu.Lock()
	meta := detachedMetaSnapshot(j)
	j.mu.Unlock()
	meta.Command = command
	writeMetaJSON(j.metaPath, meta)
}

func detachedMetaSnapshot(j *job) detachedMeta {
	return detachedMeta{
		ID:                 j.id,
		PID:                j.pid,
		PGID:               j.pid,
		StartTime:          j.startTime,
		CWD:                j.cwd,
		StopCommand:        j.stopCommand,
		OnDisconnect:       j.onDisconnect,
		DisconnectGraceSec: j.disconnectGraceSec,
		TimeoutSec:         j.timeoutSec,
		DeadlineUnix:       j.deadlineUnix,
		LastSeq:            j.lastSeq,
		SentOffset:         j.sentOffset,
	}
}

func writeMetaJSON(path string, meta detachedMeta) {
	if path == "" {
		return
	}
	// Preserve existing command if snapshot didn't include it.
	if meta.Command == "" {
		if raw, err := os.ReadFile(path); err == nil {
			var existing detachedMeta
			if json.Unmarshal(raw, &existing) == nil && existing.Command != "" {
				meta.Command = existing.Command
			}
		}
	}
	writeJSONAtomic(path, meta)
}

func writeJSONAtomic(path string, value any) {
	if path == "" {
		return
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0644); err == nil {
		if renameErr := os.Rename(tmp, path); renameErr != nil {
			_ = os.Remove(tmp)
		}
	} else {
		_ = os.Remove(tmp)
	}
}

func detachedExitPath(j *job) string {
	if j.metaPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(j.metaPath), detachedExitFile)
}

func writeDetachedExit(j *job, code int, message string) {
	writeJSONAtomic(detachedExitPath(j), detachedExit{ExitCode: code, Error: message})
}

// readDetachedExit recovers the result of a job that finished while no agent
// was watching it. A missing or corrupt file means the result is unknown.
func readDetachedExit(j *job) (int, string, bool) {
	path := detachedExitPath(j)
	if path == "" {
		return 0, "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, "", false
	}
	var exit detachedExit
	if err := json.Unmarshal(raw, &exit); err != nil {
		return 0, "", false
	}
	return exit.ExitCode, exit.Error, true
}

// scanDetachedJobs adopts detached services that survived an earlier agent
// process, or reports ones that exited while the agent was down. It also
// sweeps corrupt/incomplete service directories.
func (w *Runtime) scanDetachedJobs() {
	w.scanServiceRoot(w.servicesRoot())
	w.pruneEmptyServiceRoots()
}

func (w *Runtime) scanServiceRoot(root string) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		id := entry.Name()
		dir := filepath.Join(root, id)
		if !entry.IsDir() {
			_ = os.Remove(dir)
			continue
		}
		metaPath := filepath.Join(dir, "meta.json")
		_ = os.Remove(metaPath + ".tmp")
		_ = os.Remove(filepath.Join(dir, detachedExitFile+".tmp"))
		raw, err := os.ReadFile(metaPath)
		if err != nil {
			_ = os.RemoveAll(dir)
			continue
		}
		var meta detachedMeta
		if err := json.Unmarshal(raw, &meta); err != nil || meta.ID == "" {
			_ = os.RemoveAll(dir)
			continue
		}
		w.mu.Lock()
		_, dup := w.jobs[meta.ID]
		w.mu.Unlock()
		if dup {
			continue
		}
		logPath := filepath.Join(dir, "output.log")
		alive := processAlive(meta.PID, meta.StartTime)

		tailStop := make(chan struct{})
		j := &job{
			id:                 meta.ID,
			cancel:             func() {},
			done:               make(chan struct{}),
			pid:                meta.PID,
			startTime:          meta.StartTime,
			detached:           true,
			cwd:                meta.CWD,
			stopCommand:        meta.StopCommand,
			onDisconnect:       meta.OnDisconnect,
			disconnectGraceSec: meta.DisconnectGraceSec,
			timeoutSec:         meta.TimeoutSec,
			deadlineUnix:       meta.DeadlineUnix,
			logPath:            logPath,
			metaPath:           metaPath,
			serviceRoot:        root,
			lastSeq:            meta.LastSeq,
			sentSeq:            meta.LastSeq,
			sentOffset:         meta.SentOffset,
			tailStop:           tailStop,
		}

		w.mu.Lock()
		w.jobs[j.id] = j
		w.mu.Unlock()

		if !alive {
			w.drainDetachedLog(j)
			code, msg := -1, "service exited while agent was offline"
			if savedCode, savedMsg, ok := readDetachedExit(j); ok {
				code, msg = savedCode, savedMsg
			}
			j.mu.Lock()
			j.finished = true
			j.exitedWhileOffline = true
			j.exitCode = int32(code)
			j.errMsg = msg
			j.mu.Unlock()
			close(j.done)
			continue
		}

		logger.Info("Adopted running detached service %s (pid %d)", j.id, j.pid)
		tailDone := make(chan struct{})
		go func() {
			defer close(tailDone)
			w.tailDetachedLog(j, tailStop)
		}()
		go w.monitorAdoptedProcess(j, tailStop, tailDone)
	}
}

// monitorAdoptedProcess watches a detached service that survived an agent
// restart. It honours the deadline recorded before the restart, so a hung job
// still times out, and uses the exit status file left by the old agent when
// there is one.
func (w *Runtime) monitorAdoptedProcess(j *job, tailStop chan struct{}, tailDone <-chan struct{}) {
	ticker := time.NewTicker(adoptedPollInterval)
	defer ticker.Stop()

	var timedOut bool
	var killTimer *time.Timer
	stopKillTimer := func() {
		if killTimer != nil {
			killTimer.Stop()
			killTimer = nil
		}
	}
	defer stopKillTimer()

	for {
		select {
		case <-tailStop:
			<-tailDone
			return
		case <-ticker.C:
			if !timedOut && j.deadlineUnix > 0 && time.Now().Unix() >= j.deadlineUnix {
				timedOut = true
				logger.Info("Adopted service %s reached its timeout after %ds", j.id, j.timeoutSec)
				_ = syscall.Kill(-j.pid, syscall.SIGTERM)
				killTimer = time.AfterFunc(jobStopGrace, func() {
					_ = syscall.Kill(-j.pid, syscall.SIGKILL)
				})
			}
			if processAlive(j.pid, j.startTime) {
				continue
			}
			stopKillTimer()
			j.stopTailing()
			<-tailDone
			w.drainDetachedLog(j)
			close(j.done)
			code, msg := -1, "adopted detached service exited"
			if timedOut {
				msg = fmt.Sprintf("timed out after %ds", j.timeoutSec)
			} else if savedCode, savedMsg, ok := readDetachedExit(j); ok {
				code, msg = savedCode, savedMsg
			}
			writeDetachedExit(j, code, msg)
			w.finishJob(j, code, msg)
			return
		}
	}
}

func (w *Runtime) cancelDetachedJob(j *job) {
	if j.stopCommand != "" {
		w.runStopCommand(j.stopCommand, j.cwd)
	}
	if !processAlive(j.pid, j.startTime) {
		return
	}
	_ = syscall.Kill(-j.pid, syscall.SIGTERM)
	deadline := time.Now().Add(jobStopGrace)
	for time.Now().Before(deadline) {
		if !processAlive(j.pid, j.startTime) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = syscall.Kill(-j.pid, syscall.SIGKILL)
}

func (w *Runtime) runStopCommand(stopCmd, cwd string) {
	shell := w.cfg.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), stopCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-c", stopCmd)
	if cwd != "" {
		cmd.Dir = cwd
	}
	if err := cmd.Run(); err != nil {
		logger.Warn("Stop command failed: %v", err)
	}
}

func (w *Runtime) setDisconnectPolicy(policy string, graceSec int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if policy == "" {
		policy = "keep_running"
	}
	if graceSec <= 0 {
		graceSec = int(defaultGraceDuration.Seconds())
	}
	w.deviceOnDisconnect = policy
	w.deviceGraceSec = graceSec
}

func (w *Runtime) cancelDisconnectTimer() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.disconnectGen++
	w.disconnectAt = time.Time{}
	if w.disconnectTimer != nil {
		w.disconnectTimer.Stop()
		w.disconnectTimer = nil
	}
}

// disconnectDeadlineLocked returns the time at which j must be stopped for
// the current disconnection. Callers hold w.mu.
func (w *Runtime) disconnectDeadlineLocked(j *job) (time.Time, bool) {
	j.mu.Lock()
	finished := j.finished
	graceStopped := j.graceStopped
	policy := j.onDisconnect
	grace := j.disconnectGraceSec
	j.mu.Unlock()
	if finished || graceStopped {
		return time.Time{}, false
	}
	if policy == "" || policy == "inherit" {
		policy = w.deviceOnDisconnect
		grace = w.deviceGraceSec
	}
	if policy != "stop_after_grace" {
		return time.Time{}, false
	}
	if grace <= 0 {
		grace = w.deviceGraceSec
	}
	if grace <= 0 {
		grace = int(defaultGraceDuration.Seconds())
	}
	return w.disconnectAt.Add(time.Duration(grace) * time.Second), true
}

// scheduleDisconnectStop arms one timer for the earliest job deadline. Each
// firing stops only the jobs whose own grace has elapsed and re-arms for the
// rest, so a short-grace job cannot cut a long-grace job short.
func (w *Runtime) scheduleDisconnectStop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.disconnectTimer != nil {
		w.disconnectTimer.Stop()
		w.disconnectTimer = nil
	}
	if w.disconnectAt.IsZero() {
		w.disconnectAt = time.Now()
	}

	gen := w.disconnectGen
	var earliest time.Time
	for _, j := range w.jobs {
		deadline, ok := w.disconnectDeadlineLocked(j)
		if !ok {
			continue
		}
		if earliest.IsZero() || deadline.Before(earliest) {
			earliest = deadline
		}
	}
	if earliest.IsZero() {
		return
	}
	w.armDisconnectTimerLocked(earliest, gen)
}

// armDisconnectTimerLocked schedules the next check. Callers hold w.mu.
func (w *Runtime) armDisconnectTimerLocked(deadline time.Time, gen uint64) {
	delay := time.Until(deadline)
	if delay < 0 {
		delay = 0
	}
	w.disconnectTimer = time.AfterFunc(delay, func() {
		w.handleDisconnectGraceExpired(gen)
	})
}

func (w *Runtime) handleDisconnectGraceExpired(gen uint64) {
	w.sendMu.Lock()
	connected := w.stream != nil
	w.sendMu.Unlock()
	if connected {
		return
	}

	w.mu.Lock()
	if w.disconnectGen != gen {
		w.mu.Unlock()
		return
	}
	now := time.Now()
	var toStop []*job
	var next time.Time
	for _, j := range w.jobs {
		deadline, ok := w.disconnectDeadlineLocked(j)
		if !ok {
			continue
		}
		if !deadline.After(now) {
			j.mu.Lock()
			j.graceStopped = true
			j.mu.Unlock()
			toStop = append(toStop, j)
			continue
		}
		if next.IsZero() || deadline.Before(next) {
			next = deadline
		}
	}
	if next.IsZero() {
		w.disconnectTimer = nil
	} else {
		w.armDisconnectTimerLocked(next, gen)
	}
	w.mu.Unlock()

	for _, j := range toStop {
		logger.Info("Stopping service %s after disconnect grace elapsed", j.id)
		w.cancelJob(j.id)
	}
}

// processStat reads the state and field 22 (starttime in clock ticks) from
// /proc/<pid>/stat. It splits after the last ')' so process names containing
// spaces or parentheses cannot shift field indices.
func processStat(pid int) (byte, uint64, bool) {
	if pid <= 0 {
		return 0, 0, false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0, false
	}
	raw := string(data)
	idx := strings.LastIndexByte(raw, ')')
	if idx < 0 || idx+2 >= len(raw) {
		return 0, 0, false
	}
	fields := strings.Fields(raw[idx+2:])
	if len(fields) <= 19 {
		return 0, 0, false
	}
	val, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, 0, false
	}
	state := byte(0)
	if len(fields[0]) > 0 {
		state = fields[0][0]
	}
	return state, val, true
}

func processStartTime(pid int) (uint64, bool) {
	_, start, ok := processStat(pid)
	return start, ok
}

func processAlive(pid int, expectedStart uint64) bool {
	if pid <= 0 {
		return false
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	state, actual, ok := processStat(pid)
	// An adopted process can be left as a zombie by a parent that has not
	// reaped it. kill -0 still succeeds, but nothing is running any more.
	if ok && (state == 'Z' || state == 'X') {
		return false
	}
	if expectedStart == 0 {
		return true
	}
	return ok && actual == expectedStart
}
