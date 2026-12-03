package master

import (
	"context"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/peertransfer"
	"github.com/ss497254/gloski/internal/routine"
)

// A copy or move between two devices runs as a background operation on the
// master (pattern from Cloud Commander's fileop, MIT): the browser starts it
// and can close; progress, the current file and per-item errors are pushed on
// the fleet WebSocket. Operations live in memory only. A master restart
// forgets them; the next attempt replaces any part file left on the target.

// File operation states.
const (
	fileOpRunning   = "running"
	fileOpDone      = "done"
	fileOpFailed    = "failed"
	fileOpCancelled = "cancelled"
)

// Transfer paths: how the bytes travel.
const (
	// fileOpDirect: the target device pulls each file from the source.
	fileOpDirect = "direct"
	// fileOpMaster: the master joins a download from the source to an upload
	// to the target.
	fileOpMaster = "master"
)

// fileOpTopic is the WebSocket topic that receives file_op.updated events.
const fileOpTopic = "file_ops"

// Limits on what an operation keeps for display.
const (
	maxFileOpProblems = 200
	fileOpKeepCount   = 50
	fileOpKeepFor     = time.Hour
	fileOpPublishGap  = 500 * time.Millisecond
)

// fileOpProblem is one file that failed or was left out.
type fileOpProblem struct {
	Path  string `json:"path"`
	Error string `json:"error,omitempty"`
	Code  string `json:"code,omitempty"`
}

type fileOpSkip struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// fileOpView is the JSON form of an operation: what the API and the
// WebSocket send. It is always a copy, never shared with the running
// operation.
type fileOpView struct {
	ID           string           `json:"id"`
	Mode         string           `json:"mode"`
	State        string           `json:"state"`
	Phase        string           `json:"phase"`
	SourceDevice string           `json:"source_device"`
	SourceName   string           `json:"source_name"`
	TargetDevice string           `json:"target_device"`
	TargetName   string           `json:"target_name"`
	Items        []string         `json:"items"`
	Destination  string           `json:"destination"`
	Conflict     string           `json:"conflict"`
	Path         string           `json:"path"`
	PathReason   string           `json:"path_reason,omitempty"`
	Current      string           `json:"current,omitempty"`
	FilesDone    int              `json:"files_done"`
	FilesTotal   int              `json:"files_total"`
	BytesDone    int64            `json:"bytes_done"`
	BytesTotal   int64            `json:"bytes_total"`
	Errors       []fileOpProblem  `json:"errors"`
	Skipped      []fileOpSkip     `json:"skipped"`
	Results      []copyItemResult `json:"results"`
	Error        string           `json:"error,omitempty"`
	Code         string           `json:"code,omitempty"`
	TraceID      string           `json:"trace_id,omitempty"`
	StartedAt    time.Time        `json:"started_at"`
	FinishedAt   *time.Time       `json:"finished_at,omitempty"`
}

// fileOperation is one running or finished operation. view is guarded by mu
// and copied out by snapshot.
type fileOperation struct {
	mu     sync.Mutex
	view   fileOpView
	cancel context.CancelFunc

	// Publishing is throttled; a state change is always sent at once.
	publish     func(fileOpView)
	lastPublish time.Time
	publishWait *time.Timer
}

func (op *fileOperation) snapshot() fileOpView {
	op.mu.Lock()
	defer op.mu.Unlock()
	return op.copyLocked()
}

func (op *fileOperation) copyLocked() fileOpView {
	view := op.view
	view.Items = append([]string(nil), op.view.Items...)
	view.Errors = append([]fileOpProblem{}, op.view.Errors...)
	view.Skipped = append([]fileOpSkip{}, op.view.Skipped...)
	view.Results = append([]copyItemResult{}, op.view.Results...)
	if op.view.FinishedAt != nil {
		finished := *op.view.FinishedAt
		view.FinishedAt = &finished
	}
	return view
}

// update changes the operation under its lock and publishes the result:
// at once when force is set, otherwise at most every fileOpPublishGap.
func (op *fileOperation) update(force bool, change func(view *fileOpView)) {
	op.mu.Lock()
	change(&op.view)
	if op.publish == nil {
		op.mu.Unlock()
		return
	}
	now := time.Now()
	if force || now.Sub(op.lastPublish) >= fileOpPublishGap {
		if op.publishWait != nil {
			op.publishWait.Stop()
			op.publishWait = nil
		}
		op.lastPublish = now
		view := op.copyLocked()
		op.mu.Unlock()
		op.publish(view)
		return
	}
	if op.publishWait == nil {
		op.publishWait = time.AfterFunc(fileOpPublishGap-now.Sub(op.lastPublish), func() {
			op.mu.Lock()
			op.publishWait = nil
			op.lastPublish = time.Now()
			view := op.copyLocked()
			op.mu.Unlock()
			op.publish(view)
		})
	}
	op.mu.Unlock()
}

// fileOpManager holds the operations in memory.
type fileOpManager struct {
	mu  sync.Mutex
	ops map[string]*fileOperation

	publish func(fileOpView)
	now     func() time.Time
	// keepCount and keepFor bound finished operations: the newest keepCount
	// are kept, and none longer than keepFor after it finished.
	keepCount int
	keepFor   time.Duration
}

func newFileOpManager(publish func(fileOpView)) *fileOpManager {
	return &fileOpManager{
		ops:       make(map[string]*fileOperation),
		publish:   publish,
		now:       time.Now,
		keepCount: fileOpKeepCount,
		keepFor:   fileOpKeepFor,
	}
}

// add registers a new running operation.
func (m *fileOpManager) add(view fileOpView, cancel context.CancelFunc) *fileOperation {
	view.ID = uuid.NewString()
	view.State = fileOpRunning
	view.StartedAt = m.now().UTC()
	if view.Errors == nil {
		view.Errors = []fileOpProblem{}
	}
	if view.Skipped == nil {
		view.Skipped = []fileOpSkip{}
	}
	if view.Results == nil {
		view.Results = []copyItemResult{}
	}
	op := &fileOperation{view: view, cancel: cancel, publish: m.publish}
	m.mu.Lock()
	m.ops[view.ID] = op
	m.pruneLocked()
	m.mu.Unlock()
	return op
}

func (m *fileOpManager) get(id string) *fileOperation {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ops[id]
}

// list returns every kept operation, newest first.
func (m *fileOpManager) list() []fileOpView {
	m.mu.Lock()
	m.pruneLocked()
	ops := make([]*fileOperation, 0, len(m.ops))
	for _, op := range m.ops {
		ops = append(ops, op)
	}
	m.mu.Unlock()
	views := make([]fileOpView, 0, len(ops))
	for _, op := range ops {
		views = append(views, op.snapshot())
	}
	sort.Slice(views, func(i, j int) bool { return views[i].StartedAt.After(views[j].StartedAt) })
	return views
}

// pruneLocked drops finished operations past keepFor, and the oldest
// finished ones beyond keepCount. Running operations are never dropped.
func (m *fileOpManager) pruneLocked() {
	type finished struct {
		id string
		at time.Time
	}
	var done []finished
	cutoff := m.now().Add(-m.keepFor)
	for id, op := range m.ops {
		view := op.snapshot()
		if view.FinishedAt == nil {
			continue
		}
		if view.FinishedAt.Before(cutoff) {
			delete(m.ops, id)
			continue
		}
		done = append(done, finished{id: id, at: *view.FinishedAt})
	}
	if len(done) <= m.keepCount {
		return
	}
	sort.Slice(done, func(i, j int) bool { return done[i].at.After(done[j].at) })
	for _, entry := range done[m.keepCount:] {
		delete(m.ops, entry.id)
	}
}

// finish records the final state once.
func (m *fileOpManager) finish(op *fileOperation, state, message, code string) {
	at := m.now().UTC()
	op.update(true, func(view *fileOpView) {
		if view.FinishedAt != nil {
			return
		}
		view.State = state
		view.Phase = "finished"
		view.Current = ""
		view.Error = message
		view.Code = code
		view.FinishedAt = &at
	})
}

// replayTo sends every kept operation to one new subscriber.
func (m *fileOpManager) replayTo(reply func(fleet.Event)) {
	for _, view := range m.list() {
		reply(fleet.Event{Type: "file_op.updated", Operation: view})
	}
}

func (t *Tower) handleListFileOps(w http.ResponseWriter, r *http.Request) {
	httpapi.SuccessWithMessage(w, t.fileOps.list())
}

func (t *Tower) handleGetFileOp(w http.ResponseWriter, r *http.Request) {
	op := t.fileOps.get(r.PathValue("id"))
	if op == nil {
		httpapi.NotFound(w, "file operation not found (operations are kept for an hour and lost when the master restarts)")
		return
	}
	httpapi.SuccessWithMessage(w, op.snapshot())
}

// handleCancelFileOp stops a running operation. The answer may still say
// "running": the state turns to "cancelled" once the current file has been
// stopped and its part file removed, and that change is pushed as usual.
func (t *Tower) handleCancelFileOp(w http.ResponseWriter, r *http.Request) {
	op := t.fileOps.get(r.PathValue("id"))
	if op == nil {
		httpapi.NotFound(w, "file operation not found")
		return
	}
	op.cancel()
	httpapi.SuccessWithMessage(w, op.snapshot())
}

// startFileOp starts a copy or move between two devices in the background and
// answers 202 with the new operation. The request has been validated and its
// conflicts checked.
func (d *deviceHandlers) startFileOp(w http.ResponseWriter, r *http.Request, request copyRequest) {
	target := r.PathValue("id")
	name := func(id string) string {
		if d.fleetSvc != nil {
			if device, err := d.fleetSvc.Get(id); err == nil && device != nil && device.Name != "" {
				return device.Name
			}
		}
		return id
	}
	direct := d.directTransfers == nil || d.directTransfers()
	view := fileOpView{
		Mode:         request.Mode,
		Phase:        "scanning",
		SourceDevice: request.SourceDevice,
		SourceName:   name(request.SourceDevice),
		TargetDevice: target,
		TargetName:   name(target),
		Items:        append([]string(nil), request.Items...),
		Destination:  request.Destination,
		Conflict:     request.Conflict,
		Path:         fileOpDirect,
		TraceID:      logger.Trace(r.Context()),
	}
	if !direct {
		view.Path, view.PathReason = fileOpMaster, "direct transfers are turned off in Settings"
	}

	// The operation outlives this request: keep its trace, not its
	// cancellation, and stop it when the master stops.
	lifetime := d.lifetime
	if lifetime == nil {
		lifetime = context.Background()
	}
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
	stopWithMaster := context.AfterFunc(lifetime, cancel)
	op := d.fileOps.add(view, cancel)

	runner := &fileOpRunner{
		agents:      d.agentService,
		devices:     d,
		manager:     d.fileOps,
		op:          op,
		source:      request.SourceDevice,
		target:      target,
		mode:        request.Mode,
		conflict:    request.Conflict,
		destination: request.Destination,
		items:       append([]string(nil), request.Items...),
		direct:      direct,
		dialTimeout: peerDialTimeout,
		idle:        fileOpTransferIdle,
	}
	go routine.SafeWrap(func() {
		defer stopWithMaster()
		defer cancel()
		runner.run(ctx)
	})

	httpapi.JSON(w, http.StatusAccepted, httpapi.Response{Success: true, Data: op.snapshot()})
}

// Timeouts of a copy between devices; tests shorten them.
var (
	peerDialTimeout    = peertransfer.DefaultDialTimeout
	fileOpTransferIdle = peertransfer.DefaultIdleTimeout
)
