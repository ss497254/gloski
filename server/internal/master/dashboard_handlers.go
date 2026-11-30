package master

import (
	"context"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/master/agentstream"
)

// dashboardHandlers owns fleet health aggregation, dashboard issue generation,
// and master node self-testing.
type dashboardHandlers struct {
	fleetSvc     *fleet.Registry
	agentService *agentstream.Service
	checkStore   func() *checks.Store
	startedAt    time.Time
	touchStats   func()
	dataDir      string
	masterDBPath string
	db           *database.Database
	dist         *agentdist.Dist
	maintenance  func() (time.Time, error)
	logReady     func() bool
	agentAddrs   func() []string
	agentURL     func() (string, error)
	ctx          context.Context

	samplesMu      sync.Mutex
	runtimeSamples []runtimeSample
}
