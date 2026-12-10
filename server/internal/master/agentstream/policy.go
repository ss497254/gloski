package agentstream

import (
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/proto/agentv1"
)

// SetMasterGrace sets how long agents may go without the master before they
// stop everything and exit, and pushes it to every connected agent. Agents
// that connect later get it in their registration reply.
func (svc *Service) SetMasterGrace(sec int) {
	if sec <= 0 || int64(sec) == svc.masterGraceSec.Swap(int64(sec)) {
		return
	}
	svc.mu.RLock()
	conns := make([]*connection, 0, len(svc.connections))
	for _, conn := range svc.connections {
		conns = append(conns, conn)
	}
	svc.mu.RUnlock()
	for _, conn := range conns {
		if err := conn.send(&agentv1.MasterMessage{
			Payload: &agentv1.MasterMessage_PolicyUpdate{
				PolicyUpdate: &agentv1.PolicyUpdate{MasterGraceSec: int32(sec)},
			},
		}); err != nil {
			logger.Warn("Failed to send the grace period to %s: %v", conn.deviceID, err)
		}
	}
}

// MasterGrace is the grace period sent to agents, in seconds.
func (svc *Service) MasterGrace() int {
	return int(svc.masterGraceSec.Load())
}

// SyncStatsStreams pushes live stats stream cadence updates to connected agents
// whenever their desired interval changes (e.g. 2s for a per-device viewer,
// 5s for fleet-wide subscribers, 0 when idle).
func (svc *Service) SyncStatsStreams(wantInterval func(deviceID string) int) {
	svc.mu.RLock()
	conns := make([]*connection, 0, len(svc.connections))
	for _, conn := range svc.connections {
		conns = append(conns, conn)
	}
	svc.mu.RUnlock()

	for _, conn := range conns {
		conn.statsMu.Lock()
		want := int32(wantInterval(conn.deviceID))
		if conn.statsInterval == want {
			conn.statsMu.Unlock()
			continue
		}
		if err := conn.send(&agentv1.MasterMessage{
			Payload: &agentv1.MasterMessage_StatsStream{
				StatsStream: &agentv1.StatsStreamControl{
					IntervalSec: want,
				},
			},
		}); err == nil {
			conn.statsInterval = want
		}
		conn.statsMu.Unlock()
	}
}

// SetHeartbeatInterval changes the heartbeat interval, in seconds, sent to
// agents in their registration reply. Connected agents keep theirs until they
// next connect.
func (svc *Service) SetHeartbeatInterval(sec int) {
	if sec > 0 {
		svc.interval.Store(int64(sec))
	}
}
