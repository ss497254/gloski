package master

import (
	"context"
	"sync"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/metrics"
)

// deviceHandlers owns the dependencies shared by browser requests that operate
// on a device. The master wires one instance into the HTTP and transfer routes.
type deviceHandlers struct {
	agentService *agentstream.Service
	fleetSvc     *fleet.Registry
	metricStore  *metrics.Store
	touchStats   func()

	transfersMu sync.Mutex
	transfers   map[string]*transfer

	// Copies between devices: the operations, the master's lifetime (an
	// operation outlives the request that started it) and whether direct
	// device-to-device transfers are allowed.
	fileOps         *fileOpManager
	lifetime        context.Context
	directTransfers func() bool
}
