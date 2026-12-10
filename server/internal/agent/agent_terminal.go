package agent

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/ss497254/gloski/internal/files"
	"github.com/ss497254/gloski/proto/agentv1"
)

const (
	// terminalReplayBytes is the recent screen kept so a browser attaching
	// later sees what happened while nobody was watching.
	terminalReplayBytes = 128 << 10
)

// PTYSession is one shell running on a pseudo-terminal. Sessions live until a
// browser closes them explicitly or the shell exits; a browser disconnecting
// does not end them.
type PTYSession struct {
	ptmx   *os.File
	cmd    *exec.Cmd
	cancel context.CancelFunc

	// sendMu serializes replay with live output so a new viewer sees one
	// ordered stream and never mixes in a chunk from before the replay.
	sendMu sync.Mutex
	mu     sync.Mutex
	// Replay ring: a fixed terminalReplayBytes array holding the most recent
	// output, oldest byte at replayStart, replayLen bytes long. Appending
	// overwrites the oldest bytes in place instead of shifting the whole
	// buffer down on every read once it fills.
	replay      []byte
	replayStart int
	replayLen   int
	startedAt   time.Time
	title       string
	cwd         string
}

func (p *PTYSession) close() {
	p.cancel()
	_ = p.ptmx.Close()
}

// remember folds chunk into the replay ring, dropping the oldest bytes when
// the ring wraps. No allocation after the ring itself is allocated once.
func (p *PTYSession) remember(chunk []byte) {
	if len(chunk) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.replay == nil {
		p.replay = make([]byte, terminalReplayBytes)
	}
	capacity := len(p.replay)
	if len(chunk) >= capacity {
		copy(p.replay, chunk[len(chunk)-capacity:])
		p.replayStart = 0
		p.replayLen = capacity
		return
	}
	if overflow := p.replayLen + len(chunk) - capacity; overflow > 0 {
		p.replayStart = (p.replayStart + overflow) % capacity
		p.replayLen -= overflow
	}
	pos := (p.replayStart + p.replayLen) % capacity
	first := min(len(chunk), capacity-pos)
	copy(p.replay[pos:], chunk[:first])
	copy(p.replay, chunk[first:])
	p.replayLen += len(chunk)
}

// replayBytes returns a copy of the ring's contents, oldest first.
func (p *PTYSession) replayBytes() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]byte, p.replayLen)
	if p.replayLen == 0 {
		return out
	}
	first := min(p.replayLen, len(p.replay)-p.replayStart)
	copy(out, p.replay[p.replayStart:p.replayStart+first])
	copy(out[first:], p.replay[:p.replayLen-first])
	return out
}

// openTerminal starts a shell, or attaches a new browser to an existing
// session when the master supplies its id.
func (rt *Runtime) openTerminal(id string, request *agentv1.TerminalOpen) {
	sessionID := strings.TrimSpace(request.GetSessionId())
	if sessionID != "" {
		rt.mu.Lock()
		existing := rt.terminals[sessionID]
		rt.mu.Unlock()
		if existing != nil {
			rt.reattachTerminal(id, sessionID, existing, request)
			return
		}
	}

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
	}
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, shell)
	cwd := strings.TrimSpace(request.GetCwd())
	if cwd != "" {
		if expanded, err := files.ExpandTilde(cwd); err == nil {
			cwd = expanded
		}
		// A stale or mistyped directory should not prevent the shell from
		// opening; it starts in the agent's working directory instead.
		if info, err := os.Stat(cwd); err == nil && info.IsDir() {
			cmd.Dir = cwd
		}
	}
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	size := &pty.Winsize{Rows: 24, Cols: 80}
	if cols, rows := request.GetCols(), request.GetRows(); cols > 0 && rows > 0 && cols <= 0xffff && rows <= 0xffff {
		size = &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}
	}
	ptmx, err := pty.StartWithSize(cmd, size)
	if err != nil {
		cancel()
		_ = rt.send(&agentv1.AgentMessage{
			RequestId: id,
			Payload: &agentv1.AgentMessage_TerminalOutput{
				TerminalOutput: &agentv1.TerminalOutput{Data: []byte(err.Error() + "\r\n"), Closed: true},
			},
		})
		return
	}

	title := strings.TrimSpace(request.GetTitle())
	if title == "" {
		title = "Terminal"
	}
	session := &PTYSession{
		ptmx:      ptmx,
		cmd:       cmd,
		cancel:    cancel,
		startedAt: time.Now(),
		title:     title,
		cwd:       cwd,
	}
	if sessionID == "" {
		sessionID = id
	}
	rt.mu.Lock()
	rt.terminals[sessionID] = session
	rt.mu.Unlock()

	go rt.pumpTerminal(sessionID, session)
}

// reattachTerminal sends the recent output to a returning browser and resumes
// live forwarding. The session's title stays shared across browsers.
func (rt *Runtime) reattachTerminal(requestID, sessionID string, session *PTYSession, request *agentv1.TerminalOpen) {
	session.sendMu.Lock()
	defer session.sendMu.Unlock()

	session.mu.Lock()
	if title := strings.TrimSpace(request.GetTitle()); title != "" {
		session.title = title
	}
	session.mu.Unlock()
	replay := session.replayBytes()

	if len(replay) > 0 {
		_ = rt.send(&agentv1.AgentMessage{
			RequestId: requestID,
			Payload: &agentv1.AgentMessage_TerminalOutput{
				TerminalOutput: &agentv1.TerminalOutput{Data: replay, ReplayFor: request.GetViewerToken()},
			},
		})
	}
	if cols, rows := request.GetCols(), request.GetRows(); cols > 0 && rows > 0 && cols <= 0xffff && rows <= 0xffff {
		_ = pty.Setsize(session.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	}
}

// pumpTerminal forwards PTY output on the stream. The master fans it out to
// every browser attached to the session; nothing here ends the shell.
func (rt *Runtime) pumpTerminal(id string, session *PTYSession) {
	defer func() {
		rt.mu.Lock()
		if rt.terminals[id] == session {
			delete(rt.terminals, id)
		}
		rt.mu.Unlock()
		session.close()
		// Reap through Cmd so CommandContext's watcher can finish. Calling
		// Process.Wait directly leaves that goroutine behind and can let its
		// Cancel fire against a reused pid.
		_ = session.cmd.Wait()
		_ = rt.send(&agentv1.AgentMessage{
			RequestId: id,
			Payload: &agentv1.AgentMessage_TerminalOutput{
				TerminalOutput: &agentv1.TerminalOutput{Closed: true},
			},
		})
	}()

	buffer := make([]byte, 16*1024)
	for {
		n, err := session.ptmx.Read(buffer)
		if n > 0 {
			// Send the read buffer directly: rt.send marshals synchronously,
			// before the next Read reuses it. remember copies into the ring.
			session.sendMu.Lock()
			// Remember under sendMu: reattach snapshots the replay buffer while
			// holding the same lock, so a chunk cannot land in the snapshot and
			// then be sent again as live output.
			session.remember(buffer[:n])
			// A stream interruption must not end the PTY: returning here would
			// run the deferred cleanup and kill the shell. Output stays in the
			// replay buffer until a viewer reconnects.
			_ = rt.send(&agentv1.AgentMessage{
				RequestId: id,
				Payload: &agentv1.AgentMessage_TerminalOutput{
					TerminalOutput: &agentv1.TerminalOutput{Data: buffer[:n]},
				},
			})
			session.sendMu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (rt *Runtime) terminalInput(id string, data []byte) {
	rt.mu.Lock()
	session := rt.terminals[id]
	rt.mu.Unlock()
	if session == nil {
		return
	}
	_, _ = session.ptmx.Write(data)
}

func (rt *Runtime) resizeTerminal(id string, cols, rows uint32) {
	rt.mu.Lock()
	session := rt.terminals[id]
	rt.mu.Unlock()
	if session == nil || cols == 0 || rows == 0 || cols > 0xffff || rows > 0xffff {
		return
	}
	_ = pty.Setsize(session.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

func (rt *Runtime) closeTerminal(id string) {
	rt.mu.Lock()
	session := rt.terminals[id]
	delete(rt.terminals, id)
	rt.mu.Unlock()
	if session != nil {
		session.close()
	}
}

type terminalState struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CWD       string `json:"cwd"`
	StartedAt string `json:"started_at"`
}

// handleTerminalList reports every live PTY so any browser can offer reattach.
func (rt *Runtime) handleTerminalList(id string) {
	rt.mu.Lock()
	states := make([]terminalState, 0, len(rt.terminals))
	for sessionID, session := range rt.terminals {
		session.mu.Lock()
		states = append(states, terminalState{
			ID:        sessionID,
			Title:     session.title,
			CWD:       session.cwd,
			StartedAt: session.startedAt.UTC().Format(time.RFC3339),
		})
		session.mu.Unlock()
	}
	rt.mu.Unlock()
	raw, _ := json.Marshal(states)
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload: &agentv1.AgentMessage_TerminalListResult{
			TerminalListResult: &agentv1.TerminalListResult{Json: string(raw)},
		},
	})
}
