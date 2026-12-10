package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

const (
	// jobStopGrace is how long a cancelled job gets between SIGTERM and
	// SIGKILL, and how long output pipes may stay open after the shell itself
	// has exited.
	jobStopGrace = 5 * time.Second
	// jobReplayBytes bounds the output each job keeps in memory for replay
	// after a reconnect. Older output is dropped first; the master marks the
	// gap in the log.
	jobReplayBytes = 4 << 20
	// Output is gathered into chunks of up to jobChunkBytes, or whatever
	// arrived within jobChunkDelay. A command that prints a line at a time
	// would otherwise cost the master one message and one database write per
	// line.
	jobChunkBytes = 128 << 10
	jobChunkDelay = 100 * time.Millisecond
)

type outputChunk struct {
	seq    uint64
	data   []byte
	stderr bool
}

// job is one command and the output the master may still need. It exists
// from dispatch until the master acknowledges the result, independent of
// whether a stream is connected.
type job struct {
	id     string
	trace  string // trace ID of the request that started the job, for its log lines
	cancel context.CancelFunc
	done   chan struct{} // closed once the process has exited

	// mu orders output: chunks are appended and sent under it, so the master
	// always receives them in sequence.
	mu      sync.Mutex
	chunks  []outputChunk // consecutive sequence numbers, oldest first
	size    int
	lastSeq uint64 // newest chunk produced
	sentSeq uint64 // newest chunk handed to the stream

	// pending is output not yet cut into a chunk; pendingTimer cuts it after
	// jobChunkDelay if it does not fill up first.
	pending       []byte
	pendingStderr bool
	pendingTimer  *time.Timer
	flushing      bool // one flush goroutine at a time sends unsent chunks

	pid         int
	cwd         string
	stopCommand string

	finished   bool
	exitCode   int32
	errMsg     string
	resultSent bool
}

func buildJobEnv(extra map[string]string) []string {
	if len(extra) == 0 {
		return nil
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	env := os.Environ()
	for _, k := range keys {
		v := strings.ReplaceAll(extra[k], "\x00", "")
		env = append(env, k+"="+v)
	}
	return env
}

// startJob runs a command. The job is registered before this returns so a
// Cancel that follows immediately on the stream always finds it.
func (rt *Runtime) startJob(ctx context.Context, id string, request *agentv1.RunJob) {
	trace := logger.Trace(ctx)
	var cancel context.CancelFunc
	if timeoutSec := request.GetTimeoutSec(); timeoutSec > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	} else {
		ctx, cancel = context.WithCancel(context.Background())
	}
	j := &job{
		id:          id,
		trace:       trace,
		cancel:      cancel,
		done:        make(chan struct{}),
		cwd:         strings.TrimSpace(request.GetCwd()),
		stopCommand: strings.TrimSpace(request.GetStopCommand()),
		// Preallocating the gather buffer kills the append-doubling copies
		// across the first chunk of every job.
		pending: make([]byte, 0, jobChunkBytes),
	}

	rt.mu.Lock()
	if _, exists := rt.jobs[id]; exists {
		rt.mu.Unlock()
		cancel()
		return // duplicate dispatch
	}
	rt.jobs[id] = j
	rt.mu.Unlock()

	go rt.runJob(ctx, j, request)
}

func (rt *Runtime) runJob(ctx context.Context, j *job, request *agentv1.RunJob) {
	defer close(j.done)
	defer j.cancel()

	shell := rt.cfg.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	command := exec.CommandContext(ctx, shell, "-c", request.GetCommand())
	if cwd := strings.TrimSpace(request.GetCwd()); cwd != "" {
		command.Dir = cwd
	}
	if env := buildJobEnv(request.GetEnv()); len(env) > 0 {
		command.Env = env
	}
	// The shell gets its own process group so cancelling reaches everything it
	// started, not just the shell.
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		return syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
	}
	// exec copies output through these writers and Wait returns only after
	// the copy is done, so no trailing output is lost. WaitDelay bounds that
	// wait when a background child keeps the pipes open.
	command.WaitDelay = jobStopGrace
	command.Stdout = &jobOutput{runtime: rt, job: j}
	command.Stderr = &jobOutput{runtime: rt, job: j, stderr: true}

	if err := command.Start(); err != nil {
		rt.finishJob(j, -1, err.Error())
		return
	}
	pid := command.Process.Pid
	j.mu.Lock()
	j.pid = pid
	j.mu.Unlock()
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: j.id,
		Payload: &agentv1.AgentMessage_JobStarted{
			JobStarted: &agentv1.JobStarted{Pid: int32(pid)},
		},
	})

	err := command.Wait()
	if ctx.Err() != nil {
		// Cancelled or timed out: make sure nothing that ignored SIGTERM is left behind.
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}

	code := 0
	message := ""
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		code = -1
		message = fmt.Sprintf("timed out after %ds", request.GetTimeoutSec())
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay means the shell exited but a child still held the
		// output pipe; the shell's own exit status is what counts.
		if command.ProcessState != nil {
			code = command.ProcessState.ExitCode()
		}
		if code != 0 {
			message = command.ProcessState.String()
		}
	default:
		message = err.Error()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	rt.finishJob(j, code, message)
}

// jobOutput receives one output stream of a job.
type jobOutput struct {
	runtime *Runtime
	job     *job
	stderr  bool
}

// Write never fails: while the master is unreachable the output waits in the
// job's replay buffer instead of breaking the command's pipe.
func (o *jobOutput) Write(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	j := o.job
	j.mu.Lock()
	// stdout and stderr share one buffer so their order is kept; a switch
	// between them ends the chunk.
	if len(j.pending) > 0 && j.pendingStderr != o.stderr {
		j.cutPendingLocked()
	}
	j.pendingStderr = o.stderr
	j.pending = append(j.pending, data...)
	full := len(j.pending) >= jobChunkBytes
	if full {
		j.cutPendingLocked()
	} else if j.pendingTimer == nil {
		j.pendingTimer = time.AfterFunc(jobChunkDelay, func() {
			j.mu.Lock()
			j.cutPendingLocked()
			j.mu.Unlock()
			o.runtime.flush(j)
		})
	}
	j.mu.Unlock()
	if full {
		// Sends happen outside j.mu (see flush): a stalled stream must not
		// freeze this job's producer or any other sender.
		o.runtime.flush(j)
	}
	return len(data), nil
}

// cutPendingLocked turns the gathered output into the next numbered chunk.
// Callers hold j.mu.
func (j *job) cutPendingLocked() {
	if j.pendingTimer != nil {
		j.pendingTimer.Stop()
		j.pendingTimer = nil
	}
	if len(j.pending) == 0 {
		return
	}
	j.lastSeq++
	j.chunks = append(j.chunks, outputChunk{seq: j.lastSeq, data: j.pending, stderr: j.pendingStderr})
	j.size += len(j.pending)
	// Fresh buffer at full chunk capacity: the chunk's slice is retained for
	// replay and possibly sent by the flusher without j.mu, so it must never
	// be appended to again.
	j.pending = make([]byte, 0, jobChunkBytes)
	for j.size > jobReplayBytes && len(j.chunks) > 1 {
		j.size -= len(j.chunks[0].data)
		j.chunks[0].data = nil
		j.chunks = j.chunks[1:]
	}
}

func (rt *Runtime) finishJob(j *job, code int, message string) {
	j.mu.Lock()
	j.cutPendingLocked()
	j.finished = true
	j.exitCode = int32(code)
	j.errMsg = message
	j.mu.Unlock()
	// Logging formats under no lock: the text+JSON double format is real CPU
	// and finishJob is not the data path.
	slog.InfoContext(logger.WithTrace(context.Background(), j.trace), "job finished",
		logger.KeyJob, j.id, "exit_code", code, "error", message)
	rt.flush(j)
}

// flush sends, in order, every chunk the master has not been handed yet,
// then the result if the job is done. It stops quietly at the first failure;
// the next reconnect rewinds and replays.
//
// Sends happen without j.mu held: rt.send takes the global sendMu and can
// block on gRPC flow control, and holding j.mu across it froze the job's
// producer (and, through sendMu, every other sender) behind one stalled
// stream. A single-flusher flag preserves order instead: concurrent callers
// (Write, the chunk timer, finishJob, reconnect replay) return at once and
// the active flusher loops until it catches up with everything produced
// meanwhile. Chunk data slices are immutable after their cut, so sending a
// snapshot outside the lock is safe.
func (rt *Runtime) flush(j *job) {
	j.mu.Lock()
	if j.flushing {
		j.mu.Unlock()
		return
	}
	j.flushing = true
	j.mu.Unlock()

	for {
		j.mu.Lock()
		// Sequence numbers are consecutive, so the next unsent chunk is at a
		// fixed offset. A negative offset means older output was dropped.
		start := 0
		if len(j.chunks) > 0 {
			if first := j.chunks[0].seq; j.sentSeq+1 > first {
				start = int(j.sentSeq + 1 - first)
			}
		}
		batch := append([]outputChunk(nil), j.chunks[start:]...)
		finished := j.finished && !j.resultSent
		exitCode, errMsg := j.exitCode, j.errMsg
		if len(batch) == 0 && !finished {
			// Nothing to send: clear the flusher flag in the same lock hold
			// that observed the empty snapshot. A finishJob landing after
			// this sees flushing=false and becomes the flusher itself; one
			// landing before it is seen by this snapshot. (The lost-wakeup
			// window this closes stranded finished results.)
			j.flushing = false
			j.mu.Unlock()
			return
		}
		j.mu.Unlock()

		sendFailed := false
		for _, chunk := range batch {
			if err := rt.send(&agentv1.AgentMessage{
				RequestId: j.id,
				Payload: &agentv1.AgentMessage_JobOutput{
					JobOutput: &agentv1.JobOutput{Chunk: chunk.data, Stderr: chunk.stderr, Seq: chunk.seq},
				},
			}); err != nil {
				sendFailed = true
				break
			}
			j.mu.Lock()
			j.sentSeq = chunk.seq
			j.mu.Unlock()
		}
		if sendFailed {
			j.mu.Lock()
			j.flushing = false
			j.mu.Unlock()
			return
		}
		if finished {
			if err := rt.send(&agentv1.AgentMessage{
				RequestId: j.id,
				Payload: &agentv1.AgentMessage_JobResult{
					JobResult: &agentv1.JobResult{ExitCode: exitCode, Error: errMsg},
				},
			}); err != nil {
				j.mu.Lock()
				j.flushing = false
				j.mu.Unlock()
				return
			}
			j.mu.Lock()
			j.resultSent = true
			j.mu.Unlock()
		}
	}
}

// jobStates reports every held job to the master during registration.
func (rt *Runtime) jobStates() []*agentv1.JobState {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	states := make([]*agentv1.JobState, 0, len(rt.jobs))
	for _, j := range rt.jobs {
		j.mu.Lock()
		states = append(states, &agentv1.JobState{
			Id:       j.id,
			LastSeq:  j.lastSeq,
			Finished: j.finished,
			ExitCode: j.exitCode,
			Error:    j.errMsg,
			Pid:      int32(j.pid),
		})
		j.mu.Unlock()
	}
	return states
}

// resumeJobs applies the master's answer: rewind each job it still tracks to
// the last chunk it stored, and stop the ones it has given up on. A job the
// master did not mention is treated as forgotten, which is also how a master
// that predates job resumption behaves.
func (rt *Runtime) resumeJobs(resumes []*agentv1.JobResume) {
	keep := make(map[string]uint64, len(resumes))
	for _, resume := range resumes {
		if !resume.GetForget() {
			keep[resume.GetId()] = resume.GetAckedSeq()
		}
	}

	rt.mu.Lock()
	defer rt.mu.Unlock()
	for id, j := range rt.jobs {
		acked, ok := keep[id]
		if !ok {
			logger.Info("Master no longer tracks job %s; dropping it", id)
			j.cancel()
			delete(rt.jobs, id)
			continue
		}
		j.mu.Lock()
		j.sentSeq = acked
		j.resultSent = false
		j.mu.Unlock()
	}
}

// flushJobs replays buffered output for every job after a reconnect.
func (rt *Runtime) flushJobs() {
	rt.mu.Lock()
	jobs := make([]*job, 0, len(rt.jobs))
	for _, j := range rt.jobs {
		jobs = append(jobs, j)
	}
	rt.mu.Unlock()
	for _, j := range jobs {
		rt.flush(j)
	}
}

func (rt *Runtime) cancelJob(id string) {
	rt.mu.Lock()
	j := rt.jobs[id]
	rt.mu.Unlock()
	if j == nil {
		return
	}
	if j.stopCommand != "" {
		go func() {
			rt.runStopCommand(j.stopCommand, j.cwd, stopCommandTimeout)
			j.cancel()
		}()
		return
	}
	j.cancel()
}

// forgetJob drops a finished job once the master has stored its result.
func (rt *Runtime) forgetJob(id string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	j := rt.jobs[id]
	if j == nil {
		return
	}
	j.mu.Lock()
	finished := j.finished
	j.mu.Unlock()
	if finished {
		delete(rt.jobs, id)
	}
}

func (rt *Runtime) handleProcesses(id string, request *agentv1.ProcessRequest) {
	limit := int(request.GetLimit())
	if limit <= 0 {
		limit = 20
	}
	processes, err := rt.stats.GetProcesses(limit, request.GetSort())
	result := &agentv1.ProcessResult{}
	if err != nil {
		result.Json = jsonLine("error", err.Error())
	} else {
		raw, marshalErr := json.Marshal(processes)
		if marshalErr != nil {
			result.Json = jsonLine("error", marshalErr.Error())
		} else {
			result.Json = string(raw)
		}
	}
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload:   &agentv1.AgentMessage_ProcessResult{ProcessResult: result},
	})
}

func jsonLine(key, value string) string {
	raw, _ := json.Marshal(map[string]string{key: value})
	return string(raw)
}
