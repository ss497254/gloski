package master

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/observability"
	"github.com/ss497254/gloski/internal/system"
	"github.com/ss497254/gloski/internal/webui"
)

// Tower construction wiring, split out of New: script broadcasts,
// agent-event hooks, handler-group construction, startup settings and
// dashboard asset loading. New itself stays in server.go.

// wireScriptBroadcasts creates the reconciler, scheduler and health runner
// and points their change notifications at the scripts WebSocket topic. It
// returns the per-device dispatch locker they share with the script HTTP
// handlers, and the broadcast function those handlers announce with.
func (t *Tower) wireScriptBroadcasts() (*deviceDispatchLocker, func(scriptID string, deleted bool)) {
	dispatchLocks := &deviceDispatchLocker{}
	broadcastScript := func(scriptID string, deleted bool) {
		if deleted {
			t.fleetEvents.BroadcastTopic("scripts", fleet.Event{Type: "script.deleted", ScriptID: scriptID})
			return
		}
		if script, err := t.scriptStore.Get(scriptID); err == nil {
			t.fleetEvents.BroadcastTopic("scripts", fleet.Event{Type: "script.updated", ScriptID: scriptID, Script: script})
		}
	}
	t.reconciler = newServiceReconciler(t.scriptStore, t.registry, t.agentService, t.stop)
	t.scheduler = newTaskScheduler(t.scriptStore, t.registry, t.agentService, t.stop)
	t.healthRunner = newServiceHealthRunner(t.scriptStore, t.agentService, t.reconciler, t.stop)
	t.scheduler.dispatchLocks = dispatchLocks
	t.reconciler.onChange = func(scriptID string) { broadcastScript(scriptID, false) }
	t.scheduler.onChange = func(scriptID string) { broadcastScript(scriptID, false) }
	t.healthRunner.onChange = func(scriptID string) { broadcastScript(scriptID, false) }
	return dispatchLocks, broadcastScript
}

// wireAgentHooks connects agent-stream events (connects, job logs and
// changes, stats) and fleet event subscriptions (topic hooks, the devices
// broadcast) to the dashboard's WebSocket topics.
func (t *Tower) wireAgentHooks(agentService *agentstream.Service) {
	registry := t.registry
	syncStatsStreams := func() {
		wantFleet := t.fleetEvents.HasTopicSubscribers("fleet:stats")
		agentService.SyncStatsStreams(func(deviceID string) int {
			// Per-device viewers get the fast cadence; the fleet-wide
			// subscription (dashboard bars) runs slower so merely opening
			// the home page does not put every agent at 2s heartbeats.
			if t.fleetEvents.HasTopicSubscribers("stats:" + deviceID) {
				return 2
			}
			if wantFleet {
				return 5
			}
			return 0
		})
	}

	agentService.SetLifecycleHooks(
		func(deviceID string) {
			t.reconciler.Wake()
			syncStatsStreams()
		},
		func(jobID string) { t.reconciler.handleJobFinish(jobID) },
	)
	agentService.SetEventHooks(
		func(delta jobs.LogDelta) {
			t.fleetEvents.BroadcastTopic("job_logs:"+delta.JobID, fleet.Event{
				Type:  "job.log",
				JobID: delta.JobID,
				Delta: delta,
			})
		},
		func(deviceID string, job *jobs.Job, deletedID string) {
			if deletedID != "" {
				t.fleetEvents.BroadcastTopic("jobs:"+deviceID, fleet.Event{
					Type:     "job.deleted",
					DeviceID: deviceID,
					JobID:    deletedID,
				})
				return
			}
			if job == nil {
				return
			}
			t.fleetEvents.BroadcastTopic("jobs:"+deviceID, fleet.Event{
				Type:     "job.updated",
				DeviceID: deviceID,
				JobID:    job.ID,
				Job:      job,
			})
			if job.Status == jobs.JobFailed || job.Status == jobs.JobAbandoned {
				t.fleetEvents.Broadcast(fleet.Event{
					Type:     "notification",
					DeviceID: deviceID,
					JobID:    job.ID,
					Notification: &fleet.Notification{
						Level:    "error",
						Title:    "Job " + job.Status,
						Message:  job.Error,
						DeviceID: deviceID,
						JobID:    job.ID,
						ScriptID: job.ScriptID,
					},
				})
			}
		},
		func(deviceID string, stats *system.Stats) {
			t.fleetEvents.BroadcastTopics([]string{"stats:" + deviceID, "fleet:stats"}, fleet.Event{
				Type:     "device.stats",
				DeviceID: deviceID,
				Stats:    stats,
			})
		},
	)
	t.fleetEvents.SetTopicsChangedHook(syncStatsStreams)
	t.fleetEvents.SetSubscribeHook(func(topic string, reply func(fleet.Event)) {
		if strings.HasPrefix(topic, "stats:") {
			deviceID := strings.TrimPrefix(topic, "stats:")
			t.touchStatsAccess()
			if dev, err := registry.Get(deviceID); err == nil && dev.Stats != nil {
				reply(fleet.Event{
					Type:     "device.stats",
					DeviceID: deviceID,
					Stats:    dev.Stats,
				})
			}
			return
		}
		if topic == fileOpTopic {
			t.fileOps.replayTo(reply)
			return
		}
		if topic == "fleet:stats" {
			t.touchStatsAccess()
			if list, err := registry.List(); err == nil {
				for i := range list {
					if list[i].Status == fleet.StatusOnline && list[i].Stats != nil {
						reply(fleet.Event{
							Type:     "device.stats",
							DeviceID: list[i].ID,
							Stats:    list[i].Stats,
						})
					}
				}
			}
		}
	})
	registry.SetOnChange(func() {
		list, err := registry.List()
		if err != nil {
			return
		}
		t.fleetEvents.Broadcast(fleet.Event{Type: "devices", Devices: list})
	})
}

// buildHandlers constructs the five HTTP handler groups with the
// dependencies each one actually uses.
func (t *Tower) buildHandlers(cfg *config.Config, agentService *agentstream.Service, dist *agentdist.Dist, agentBinary string, dispatchLocks *deviceDispatchLocker, broadcastScript func(scriptID string, deleted bool)) {
	registry := t.registry
	ctx := t.ctx
	t.scriptAPI = &scriptHandlers{
		scripts:       t.scriptStore,
		registry:      registry,
		agentService:  agentService,
		reconciler:    t.reconciler,
		dispatchLocks: dispatchLocks,
		onChange:      broadcastScript,
	}
	t.fileOps = newFileOpManager(func(view fileOpView) {
		t.fleetEvents.BroadcastTopic(fileOpTopic, fleet.Event{Type: "file_op.updated", Operation: view})
	})
	t.deviceAPI = &deviceHandlers{
		agentService: agentService,
		registry:     registry,
		metricStore:  t.metricStore,
		transfers:    make(map[string]*transfer),
		touchStats:   t.touchStatsAccess,
	}
	t.deviceAPI.fileOps = t.fileOps
	t.deviceAPI.lifetime = ctx
	t.deviceAPI.directTransfers = func() bool { return !t.directTransfersOff.Load() }
	t.deployAPI = &deployHandlers{
		registry:         registry,
		installer:        t.installer,
		actionStore:      t.actionStore,
		checkStore:       t.checkStore,
		tailnetClient:    t.tailnetClient,
		agentService:     agentService,
		dist:             dist,
		agentBinary:      agentBinary,
		agentGRPCURL:     t.agentGRPCURL,
		agentURLOverride: t.currentAgentGRPCURL,
		ctx:              ctx,
	}
	t.fleetAPI = &fleetHandlers{
		name:          t.name,
		version:       t.version,
		startedAt:     t.startedAt,
		port:          cfg.Port,
		registry:      registry,
		fleetEvents:   t.fleetEvents,
		agentService:  agentService,
		installer:     t.installer,
		dist:          dist,
		tailnetClient: t.tailnetClient,
		hasLocalAgent: func() bool { return t.localAgentProcess != nil },
		deviceTarget:  t.deployAPI.deviceTarget,
		towerInfo:     t.towerInfoPayload,
		updateConfig:  t.applyTowerSettings,
		runMaint:      t.runMaintenanceNow,
		forgetDevice: func(deviceID string) {
			_, _ = t.checkStore.DeleteDevice(ctx, deviceID)
			t.metricStore.DeleteDevice(deviceID)
		},
		ctx: ctx,
	}
	t.dashboardAPI = &dashboardHandlers{
		registry:     registry,
		agentService: agentService,
		checkStore:   func() *checks.Store { return t.checkStore },
		startedAt:    t.startedAt,
		touchStats:   t.touchStatsAccess,
		dataDir:      cfg.DataDir,
		masterDBPath: cfg.MasterDBPath(),
		db:           t.db,
		dist:         dist,
		maintenance:  t.maintenanceState,
		logReady:     func() bool { return t.logStore != nil },
		agentAddrs: func() []string {
			t.listenersMu.Lock()
			defer t.listenersMu.Unlock()
			return append([]string(nil), t.agentBoundAddrs...)
		},
		agentURL:      t.agentGRPCURL,
		agentOverride: t.currentAgentGRPCURL,
		agentPort:     cfg.Master.AgentGRPCPort,
		installer:     t.installer,
		tailnetClient: t.tailnetClient,
		ctx:           ctx,
	}
}

// applyStartupSettings folds the config-file and environment settings into
// the tower before the stored Settings values overlay them.
func (t *Tower) applyStartupSettings(cfg *config.Config, agentService *agentstream.Service) {
	if cfg.Master.DeployTimeout > 0 {
		t.deployTimeoutSec.Store(int64(cfg.Master.DeployTimeout))
	} else {
		t.deployTimeoutSec.Store(120)
	}
	if validAgentGrace(cfg.Master.AgentGrace) {
		t.agentService.SetMasterGrace(cfg.Master.AgentGrace)
	} else {
		logger.Warn("Ignoring agent_grace %d: it must be between %d and %d seconds", cfg.Master.AgentGrace, minAgentGrace, maxAgentGrace)
	}
	if observability.Valid(cfg.ObservabilityLevel) {
		observability.Set(cfg.ObservabilityLevel)
	}
	// The heartbeat hook always exists; it runs whichever probes the current
	// settings define, so a probe added on the Settings page starts at once.
	agentService.SetHeartbeatHook(func(deviceID string) {
		runner := t.probes.Load()
		if runner == nil || !t.probesActive() {
			return
		}
		runner.run(t.ctx, deviceID, t.checkStore)
	})
	origins := append([]string{}, cfg.AllowedOrigins...)
	t.allowedOriginsList.Store(&origins)
	t.loadTowerSettings()
}

// loadWebAssets reads the dashboard index: the embedded bundle is the
// fallback if a disk copy disappears while the master is running.
func (t *Tower) loadWebAssets(cfg *config.Config) {
	t.webDir = resolveWebDir(cfg.Master.WebDir)
	t.webFS = webui.FS()
	if t.webFS != nil {
		if data, err := fs.ReadFile(t.webFS, "index.html"); err == nil {
			t.indexHTML = data
		}
	}
	if t.webDir != "" {
		if data, err := os.ReadFile(filepath.Join(t.webDir, "index.html")); err == nil {
			t.indexHTML = data
		}
	}
}
