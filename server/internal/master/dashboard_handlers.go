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
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/tailnet"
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
	// agentOverride is the explicit agent URL from Settings, or "".
	agentOverride func() string
	agentPort     int
	installer     *provisioning.Installer
	tailnetClient *tailnet.Client
	ctx           context.Context

	samplesMu      sync.Mutex
	runtimeSamples []runtimeSample
}
