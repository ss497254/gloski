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
	sendMu    sync.Mutex
	mu        sync.Mutex
	buffer    []byte
	startedAt time.Time
	title     string
	cwd       string
}

func (p *PTYSession) close() {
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

// openTerminal starts a shell, or attaches a new browser to an existing
// session when the master supplies its id.
func (w *Runtime) openTerminal(id string, request *agentv1.TerminalOpen) {
	sessionID := strings.TrimSpace(request.GetSessionId())
	if sessionID != "" {
		w.mu.Lock()
		existing := w.terms[sessionID]
		w.mu.Unlock()
		if existing != nil {
			w.reattachTerminal(id, sessionID, existing, request)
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
	w.mu.Lock()
	w.terms[sessionID] = session
	w.mu.Unlock()

	go w.pumpTerminal(sessionID, session)
}

// reattachTerminal sends the recent output to a returning browser and resumes
// live forwarding. The session's title stays shared across browsers.
func (w *Runtime) reattachTerminal(requestID, sessionID string, session *PTYSession, request *agentv1.TerminalOpen) {
	session.sendMu.Lock()
	defer session.sendMu.Unlock()

	session.mu.Lock()
	if title := strings.TrimSpace(request.GetTitle()); title != "" {
		session.title = title
	}
	replay := append([]byte(nil), session.buffer...)
	session.mu.Unlock()

	if len(replay) > 0 {
		_ = w.send(&agentv1.AgentMessage{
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
func (w *Runtime) pumpTerminal(id string, session *PTYSession) {
	defer func() {
		w.mu.Lock()
		if w.terms[id] == session {
			delete(w.terms, id)
		}
		w.mu.Unlock()
		session.close()
		// Reap through Cmd so CommandContext's watcher can finish. Calling
		// Process.Wait directly leaves that goroutine behind and can let its
		// Cancel fire against a reused pid.
		_ = session.cmd.Wait()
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
			session.sendMu.Lock()
			// Remember under sendMu: reattach snapshots the replay buffer while
			// holding the same lock, so a chunk cannot land in the snapshot and
			// then be sent again as live output.
			session.remember(chunk)
			// A stream interruption must not end the PTY: returning here would
			// run the deferred cleanup and kill the shell. Output stays in the
			// replay buffer until a viewer reconnects.
			_ = w.send(&agentv1.AgentMessage{
				RequestId: id,
				Payload: &agentv1.AgentMessage_TerminalOutput{
					TerminalOutput: &agentv1.TerminalOutput{Data: chunk},
				},
			})
			session.sendMu.Unlock()
		}
		if err != nil {
			return
		}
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
	ID        string `json:"id"`
	Title     string `json:"title"`
	CWD       string `json:"cwd"`
	StartedAt string `json:"started_at"`
}

// handleTerminalList reports every live PTY so any browser can offer reattach.
func (w *Runtime) handleTerminalList(id string) {
	w.mu.Lock()
	states := make([]terminalState, 0, len(w.terms))
	for sessionID, session := range w.terms {
		session.mu.Lock()
		states = append(states, terminalState{
			ID:        sessionID,
			Title:     session.title,
			CWD:       session.cwd,
			StartedAt: session.startedAt.UTC().Format(time.RFC3339),
		})
		session.mu.Unlock()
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
