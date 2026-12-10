package master

import (
	"fmt"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
)

func (t *Tower) fleetLoop() {
	defer close(t.done)

	interval := time.Duration(t.registry.HeartbeatInterval()) * time.Second
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	lastDigest := ""
	for {
		select {
		case <-t.stop:
			return
		case <-ticker.C:
			// Nobody is listening: skip the fleet scan and digest entirely.
			// A dashboard that connects gets a snapshot on connect, and the
			// first tick after that primes the digest without broadcasting.
			if t.fleetEvents.Clients() == 0 {
				continue
			}
			if t.fleetEvents.HasTopicPrefixSubscribers("stats:") || t.fleetEvents.HasTopicSubscribers("fleet:stats") {
				t.touchStatsAccess()
			}
			list, err := t.registry.List()
			if err != nil {
				logger.Warn("Failed to refresh fleet status: %v", err)
				continue
			}
			digest := fleetStateDigest(list)
			if lastDigest != "" && digest != lastDigest {
				t.fleetEvents.Broadcast(fleet.Event{Type: "devices", Devices: list})
			}
			lastDigest = digest
		}
	}
}

// fleetStateDigest captures device status and deployment metadata (ignoring
// routine heartbeat stats/timestamps) so idle ticks do not broadcast updates
// when no client is subscribed to stats.
func fleetStateDigest(devices []fleet.Device) string {
	var b strings.Builder
	for i := range devices {
		d := &devices[i]
		depStatus := ""
		depErr := ""
		if d.Deploy != nil {
			depStatus = d.Deploy.Status
			depErr = d.Deploy.Error
		}
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s;",
			d.ID, d.Status, d.OfflineReason, depStatus, depErr)
	}
	return b.String()
}

// routes registers browser endpoints. Agent traffic never arrives here.
