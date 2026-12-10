package agentstream

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/proto/agentv1"
)

const (
	// maxTerminalBacklog bounds the output held for a browser that is reading
	// slower than the shell writes.
	maxTerminalBacklog = 4 << 20
	terminalSkipNotice = "\r\n[gloski: output skipped, the browser fell behind]\r\n"
)

// TerminalOutput is one browser's view of a PTY session. The agent stream
// pushes into it without ever blocking, because that stream also carries
// every other message for the device; the browser drains it at its own pace.
type TerminalOutput struct {
	mu      sync.Mutex
	chunks  [][]byte
	size    int
	skipped bool
	closed  bool
	wake    chan struct{}
}

func newTerminalOutput() *TerminalOutput {
	return &TerminalOutput{wake: make(chan struct{}, 1)}
}

func (o *TerminalOutput) push(data []byte) {
	if len(data) == 0 {
		return
	}
	o.mu.Lock()
	if !o.closed {
		o.chunks = append(o.chunks, data)
		o.size += len(data)
		for o.size > maxTerminalBacklog && len(o.chunks) > 1 {
			o.size -= len(o.chunks[0])
			o.chunks[0] = nil
			o.chunks = o.chunks[1:]
			o.skipped = true
		}
	}
	o.mu.Unlock()
	o.signal()
}

func (o *TerminalOutput) close() {
	o.mu.Lock()
	o.closed = true
	o.mu.Unlock()
	o.signal()
}

func (o *TerminalOutput) signal() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Next blocks until output is available and returns everything pending as
// one slice. It returns false once the session has ended and been drained,
// or when stop is closed.
func (o *TerminalOutput) Next(stop <-chan struct{}) ([]byte, bool) {
	for {
		o.mu.Lock()
		if len(o.chunks) > 0 {
			data := make([]byte, 0, o.size+len(terminalSkipNotice))
			if o.skipped {
				data = append(data, terminalSkipNotice...)
				o.skipped = false
			}
			for _, chunk := range o.chunks {
				data = append(data, chunk...)
			}
			o.chunks, o.size = nil, 0
			o.mu.Unlock()
			return data, true
		}
		closed := o.closed
		o.mu.Unlock()
		if closed {
			return nil, false
		}
		select {
		case <-o.wake:
		case <-stop:
			return nil, false
		}
	}
}

// terminalSubscribers fans one PTY's output out to every attached browser.
// Closing a browser removes only its own view; the PTY keeps running.
type terminalSubscribers struct {
	mu   sync.Mutex
	subs map[*TerminalOutput]struct{}
}

func newTerminalSubscribers() *terminalSubscribers {
	return &terminalSubscribers{subs: make(map[*TerminalOutput]struct{})}
}

func (t *terminalSubscribers) add(output *TerminalOutput) {
	t.mu.Lock()
	t.subs[output] = struct{}{}
	t.mu.Unlock()
}

func (t *terminalSubscribers) remove(output *TerminalOutput) {
	t.mu.Lock()
	delete(t.subs, output)
	remaining := len(t.subs)
	t.mu.Unlock()
	if remaining == 0 {
		output.close()
	}
}

func (t *terminalSubscribers) push(data []byte) {
	t.mu.Lock()
	outputs := make([]*TerminalOutput, 0, len(t.subs))
	for output := range t.subs {
		outputs = append(outputs, output)
	}
	t.mu.Unlock()
	for _, output := range outputs {
		output.push(data)
	}
}

func (t *terminalSubscribers) close() {
	t.mu.Lock()
	outputs := make([]*TerminalOutput, 0, len(t.subs))
	for output := range t.subs {
		outputs = append(outputs, output)
	}
	t.subs = make(map[*TerminalOutput]struct{})
	t.mu.Unlock()
	for _, output := range outputs {
		output.close()
	}
}

// OpenTerminal attaches a browser to a PTY session, starting it on the agent
// if sessionID is empty. The returned output belongs to this browser only.
func (svc *Service) OpenTerminal(ctx context.Context, deviceID, cwd string, cols, rows uint32, sessionID, title string) (*TerminalOutput, string, error) {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return nil, "", err
	}
	id := sessionID
	if id == "" {
		id = uuid.NewString()
	}
	output := newTerminalOutput()
	conn.mu.Lock()
	subscribers := conn.terminals[id]
	if subscribers == nil {
		subscribers = newTerminalSubscribers()
		conn.terminals[id] = subscribers
	}
	subscribers.add(output)
	viewerToken := uuid.NewString()
	conn.replayViews[viewerToken] = output
	conn.mu.Unlock()

	message := &agentv1.MasterMessage{
		RequestId: id,
		Payload: &agentv1.MasterMessage_TerminalOpen{
			TerminalOpen: &agentv1.TerminalOpen{
				Cwd: cwd, Cols: cols, Rows: rows, SessionId: sessionID, Title: title, ViewerToken: viewerToken,
			},
		},
	}
	if err := conn.command(ctx, message); err != nil {
		conn.mu.Lock()
		if current := conn.terminals[id]; current != nil {
			current.remove(output)
		}
		delete(conn.replayViews, viewerToken)
		conn.mu.Unlock()
		return nil, "", err
	}
	return output, id, nil
}

// RemoveTerminalViewer detaches one browser from a shared session.
func (svc *Service) RemoveTerminalViewer(deviceID, id string, output *TerminalOutput) {
	conn, err := svc.connection(deviceID)
	if err != nil || output == nil {
		return
	}
	conn.mu.Lock()
	if subscribers := conn.terminals[id]; subscribers != nil {
		subscribers.remove(output)
	}
	for token, viewer := range conn.replayViews {
		if viewer == output {
			delete(conn.replayViews, token)
		}
	}
	conn.mu.Unlock()
}

// TerminalInput forwards keystrokes to an agent PTY.
func (svc *Service) TerminalInput(deviceID, id string, data []byte) error {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return err
	}
	return conn.send(&agentv1.MasterMessage{
		RequestId: id,
		Payload: &agentv1.MasterMessage_TerminalInput{
			TerminalInput: &agentv1.TerminalInput{Data: data},
		},
	})
}

// ResizeTerminal tells an agent PTY its new window size.
func (svc *Service) ResizeTerminal(deviceID, id string, cols, rows uint32) error {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return err
	}
	return conn.send(&agentv1.MasterMessage{
		RequestId: id,
		Payload: &agentv1.MasterMessage_TerminalResize{
			TerminalResize: &agentv1.TerminalResize{Cols: cols, Rows: rows},
		},
	})
}

// TerminalInfo describes one live PTY on a device.
type TerminalInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CWD       string `json:"cwd"`
	StartedAt string `json:"started_at"`
}

// ListTerminals returns the PTY sessions still alive on an agent.
func (svc *Service) ListTerminals(ctx context.Context, deviceID string) ([]TerminalInfo, error) {
	reply, err := svc.request(ctx, deviceID, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_TerminalList{TerminalList: &agentv1.TerminalListRequest{}},
	}, processRequestTimeout)
	if err != nil {
		return nil, err
	}
	result := reply.GetTerminalListResult()
	if result == nil {
		return nil, errors.New("agent returned no terminal list")
	}
	var info []TerminalInfo
	if err := json.Unmarshal([]byte(result.GetJson()), &info); err != nil {
		return nil, err
	}
	if info == nil {
		info = []TerminalInfo{}
	}
	return info, nil
}

// CloseTerminal closes an agent PTY session for every browser.
func (svc *Service) CloseTerminal(ctx context.Context, deviceID, id string) error {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return err
	}
	return conn.command(ctx, &agentv1.MasterMessage{
		RequestId: id,
		Payload:   &agentv1.MasterMessage_TerminalClose{TerminalClose: &agentv1.TerminalClose{}},
	})
}
