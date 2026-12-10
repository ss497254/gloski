// Package agentstream implements the master side of the bidirectional gRPC
// stream used by every device, including the master's own agent.
package agentstream

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/metrics"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/proto/agentv1"
)

// DefaultMasterGrace is how long an agent may go without the master before it
// stops everything it started and exits, unless the owner sets another value.
const DefaultMasterGrace = 5 * time.Minute

const (
	defaultHeartbeatInterval = 10
	agentURLLabel            = "grpc://agent"
	fileRequestTimeout       = 20 * time.Second
	// fileCopyTimeout bounds one copy, move or recursive delete. A large tree takes
	// a while; the browser request stays open for the whole copy.
	fileCopyTimeout        = 2 * time.Hour
	processRequestTimeout  = 10 * time.Second
	hostToolRequestTimeout = 25 * time.Second
)

// checkRequestTimeout is a var so transport tests can shorten the deadline
// without waiting ten seconds for a probe that never answers.
var checkRequestTimeout = 10 * time.Second

// ErrNoAgent means the device has no live agent stream.
var ErrNoAgent = errors.New("agent is not connected")

// RemoteError is a plain error message reported by an agent, safe to show in
// the browser (for example a failed systemctl or docker command).
type RemoteError struct{ Message string }

func (e *RemoteError) Error() string { return e.Message }

// Service owns agent connections and dispatches commands to them.
type Service struct {
	agentv1.UnimplementedAgentServer

	registry *fleet.Registry
	jobs     *jobs.Store
	metrics  *metrics.Store
	// onHeartbeat, when set, is called off the stream dispatch loop so slow
	// scheduled work cannot delay job or terminal messages.
	onHeartbeat func(deviceID string)
	onConnect   func(deviceID string)
	onJobFinish func(jobID string)
	onJobLog    func(delta jobs.LogDelta)
	onJobChange func(deviceID string, job *jobs.Job, deletedID string)
	onStats     func(deviceID string, stats *system.Stats)
	onLogs      func(deviceID string, lines [][]byte)
	version     string
	// interval is the heartbeat interval in seconds sent in the registration
	// reply; the Settings page can change it for agents that connect later.
	interval atomic.Int64
	// masterGraceSec is sent to agents: past it without the master they stop
	// everything and exit.
	masterGraceSec atomic.Int64

	mu          sync.RWMutex
	connections map[string]*connection
	// rejections maps an agent name to why it was last refused.
	rejections map[string]string

	// stopping holds jobs the user cancelled, so their result is recorded as
	// stopped rather than failed.
	stopMu   sync.Mutex
	stopping map[string]struct{}
}

// New creates the master-side stream service and its job store.
func New(db *database.Database, registry *fleet.Registry, metricStore *metrics.Store, version string, interval int, jobLogDir string) (*Service, error) {
	jobStore, err := jobs.NewStore(db, jobLogDir)
	if err != nil {
		return nil, err
	}
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}
	svc := &Service{
		registry:    registry,
		jobs:        jobStore,
		metrics:     metricStore,
		version:     version,
		connections: make(map[string]*connection),
		stopping:    make(map[string]struct{}),
	}
	svc.interval.Store(int64(interval))
	svc.masterGraceSec.Store(int64(DefaultMasterGrace / time.Second))
	return svc, nil
}

// SetHeartbeatHook installs work that should run after a heartbeat is stored.
// It is called in its own goroutine so the stream dispatch loop never waits on
// it.
func (svc *Service) SetHeartbeatHook(fn func(deviceID string)) {
	svc.onHeartbeat = fn
}

// SetLifecycleHooks installs callbacks invoked when an agent connects or a job
// finishes so the service reconciler can react immediately.
func (svc *Service) SetLifecycleHooks(onConnect, onJobFinish func(id string)) {
	svc.onConnect = onConnect
	svc.onJobFinish = onJobFinish
}

// SetLogHook installs the receiver for log lines sent by agents.
func (svc *Service) SetLogHook(fn func(deviceID string, lines [][]byte)) {
	svc.onLogs = fn
}

// SetEventHooks installs callbacks invoked for real-time WebSocket broadcasts
// (live log deltas, job state updates, and device stats updates).
func (svc *Service) SetEventHooks(
	onJobLog func(delta jobs.LogDelta),
	onJobChange func(deviceID string, job *jobs.Job, deletedID string),
	onStats func(deviceID string, stats *system.Stats),
) {
	svc.onJobLog = onJobLog
	svc.onJobChange = onJobChange
	svc.onStats = onStats
}

func (svc *Service) emitJobChange(deviceID, jobID string) {
	if svc.onJobChange == nil {
		return
	}
	job, err := svc.jobs.Get(jobID)
	if err != nil {
		return
	}
	svc.onJobChange(deviceID, job, "")
}
