package master

import (
	"context"
	"sync"

	"github.com/ss497254/gloski/internal/actions"
	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/tailnet"
)

// deployHandlers owns the dependencies for deployment, remote agent lifecycle,
// diagnostics, tailnet peer discovery, and device action history/undo.
type deployHandlers struct {
	fleetSvc      *fleet.Registry
	installer     *provisioning.Installer
	lifecycle     *lifecycle
	actionStore   *actions.Store
	tailnetClient *tailnet.Client
	agentService  *agentstream.Service
	dist          *agentdist.Dist
	agentBinary   string
	agentGRPCURL  func() (string, error)
	ctx           context.Context

	// access caches the last SSH access check per device for /health; see
	// health_access.go. runMu lets one check run at a time.
	agentURLOverride func() string
	accessRunMu      sync.Mutex
	accessMu         sync.Mutex
	access           map[string]deviceAccess
}
