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
	// terminalReplayBytes is the recent screen kept so a reattaching browser
	// sees what happened while it was away.
	terminalReplayBytes = 128 << 10
	// terminalIdleTTL ends a detached session after 30 minutes without a viewer.
	terminalIdleTTL = 30 * time.Minute
)

// PTYSession is one shell running on a pseudo-terminal. A detached session
// keeps its PTY and a bounded replay buffer so a browser refresh or a dropped
// stream does not kill the shell.
type PTYSession struct {
	ptmx   *os.File
	cmd    *exec.Cmd
	cancel context.CancelFunc

	// sendMu serializes replay with live output so a reattaching browser sees
	// one ordered stream and never mixes in a chunk from before the replay.
	sendMu     sync.Mutex
	mu         sync.Mutex
	buffer     []byte
	detached   bool
	detachedAt time.Time
	startedAt  time.Time
	idleTimer  *time.Timer
	cwd        string
}

func (p *PTYSession) close() {
	p.mu.Lock()
	if p.idleTimer != nil {
		p.idleTimer.Stop()
		p.idleTimer = nil
	}
	p.mu.Unlock()
	p.cancel()
	_ = p.ptmx.Close()
}

func (p *PTYSession) remember(chunk []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.buffer = append(p.buffer, chunk...)
	if len(p.buffer) > terminalReplayBytes {
		extra := len(p.buffer) - terminalReplayBytes
		copy(p.buffer, p.buffer[extra:])
		p.buffer = p.buffer[:terminalReplayBytes]
	}
}

func (p *PTYSession) isDetached() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.detached
}

// openTerminal starts a shell, or reattaches to an existing detached session
// when the master supplies its session id.
func (w *Runtime) openTerminal(id string, request *agentv1.TerminalOpen) {
	sessionID := strings.TrimSpace(request.GetSessionId())
	if sessionID != "" {
		w.mu.Lock()
		existing := w.terms[sessionID]
		w.mu.Unlock()
		if existing != nil {
			w.reattachTerminal(sessionID, existing, request)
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
		_ = w.send(&agentv1.AgentMessage{
			RequestId: id,
			Payload: &agentv1.AgentMessage_TerminalOutput{
				TerminalOutput: &agentv1.TerminalOutput{Data: []byte(err.Error() + "\r\n"), Closed: true},
			},
		})
		return
	}

	session := &PTYSession{
		ptmx:      ptmx,
		cmd:       cmd,
		cancel:    cancel,
		startedAt: time.Now(),
		cwd:       cwd,
	}
	if sessionID == "" {
		sessionID = id
	}
	w.mu.Lock()
	w.terms[sessionID] = session
	w.mu.Unlock()

	go w.pumpTerminal(sessionID, session)
}

// reattachTerminal sends the recent output to a returning browser and resumes
// live forwarding.
func (w *Runtime) reattachTerminal(id string, session *PTYSession, request *agentv1.TerminalOpen) {
	session.sendMu.Lock()
	defer session.sendMu.Unlock()

	session.mu.Lock()
	session.detached = false
	session.detachedAt = time.Time{}
	if session.idleTimer != nil {
		session.idleTimer.Stop()
		session.idleTimer = nil
	}
	replay := append([]byte(nil), session.buffer...)
	session.mu.Unlock()

	if len(replay) > 0 {
		_ = w.send(&agentv1.AgentMessage{
			RequestId: id,
			Payload: &agentv1.AgentMessage_TerminalOutput{
				TerminalOutput: &agentv1.TerminalOutput{Data: replay},
			},
		})
	}
	if cols, rows := request.GetCols(), request.GetRows(); cols > 0 && rows > 0 && cols <= 0xffff && rows <= 0xffff {
		_ = pty.Setsize(session.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	}
}

// pumpTerminal forwards PTY output. When no browser is attached, output is
// kept only in the replay buffer; the shell keeps running until it exits or
// its idle timer fires.
func (w *Runtime) pumpTerminal(id string, session *PTYSession) {
	defer func() {
		w.mu.Lock()
		if w.terms[id] == session {
			delete(w.terms, id)
		}
		w.mu.Unlock()
		session.close()
		_, _ = session.cmd.Process.Wait()
		_ = w.send(&agentv1.AgentMessage{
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
			chunk := make([]byte, n)
			copy(chunk, buffer[:n])
			session.remember(chunk)
			if !session.isDetached() {
				session.sendMu.Lock()
				sendErr := w.send(&agentv1.AgentMessage{
					RequestId: id,
					Payload: &agentv1.AgentMessage_TerminalOutput{
						TerminalOutput: &agentv1.TerminalOutput{Data: chunk},
					},
				})
				session.sendMu.Unlock()
				if sendErr != nil {
					w.detachTerminal(id, session)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

// detachTerminal marks a session as having no viewer and starts its idle
// countdown. It is safe to call more than once.
func (w *Runtime) detachTerminal(id string, session *PTYSession) {
	session.mu.Lock()
	if session.detached && session.idleTimer != nil {
		session.mu.Unlock()
		return
	}
	session.detached = true
	session.detachedAt = time.Now()
	if session.idleTimer != nil {
		session.idleTimer.Stop()
	}
	session.idleTimer = time.AfterFunc(terminalIdleTTL, func() {
		w.closeTerminal(id)
	})
	session.mu.Unlock()
}

// TerminalDetach handles the browser closing its WebSocket without ending the shell.
func (w *Runtime) terminalDetach(id string) {
	w.mu.Lock()
	session := w.terms[id]
	w.mu.Unlock()
	if session != nil {
		w.detachTerminal(id, session)
	}
}

func (w *Runtime) terminalInput(id string, data []byte) {
	w.mu.Lock()
	session := w.terms[id]
	w.mu.Unlock()
	if session == nil {
		return
	}
	_, _ = session.ptmx.Write(data)
}

func (w *Runtime) resizeTerminal(id string, cols, rows uint32) {
	w.mu.Lock()
	session := w.terms[id]
	w.mu.Unlock()
	if session == nil || cols == 0 || rows == 0 || cols > 0xffff || rows > 0xffff {
		return
	}
	_ = pty.Setsize(session.ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
}

func (w *Runtime) closeTerminal(id string) {
	w.mu.Lock()
	session := w.terms[id]
	delete(w.terms, id)
	w.mu.Unlock()
	if session != nil {
		session.close()
	}
}

type terminalState struct {
	ID         string `json:"id"`
	CWD        string `json:"cwd"`
	StartedAt  string `json:"started_at"`
	DetachedAt string `json:"detached_at,omitempty"`
}

// handleTerminalList reports every live PTY so the master can offer reattach.
func (w *Runtime) handleTerminalList(id string) {
	w.mu.Lock()
	states := make([]terminalState, 0, len(w.terms))
	for sessionID, session := range w.terms {
		session.mu.Lock()
		state := terminalState{
			ID:        sessionID,
			CWD:       session.cwd,
			StartedAt: session.startedAt.UTC().Format(time.RFC3339),
		}
		if session.detached {
			state.DetachedAt = session.detachedAt.UTC().Format(time.RFC3339)
		}
		session.mu.Unlock()
		states = append(states, state)
	}
	w.mu.Unlock()
	raw, _ := json.Marshal(states)
	_ = w.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload: &agentv1.AgentMessage_TerminalListResult{
			TerminalListResult: &agentv1.TerminalListResult{Json: string(raw)},
		},
	})
}
