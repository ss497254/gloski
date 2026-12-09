package master

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
)

// The master owns every agent's lifecycle. Agents do not restart, update or
// reinstall themselves; this loop does it for them over SSH. For each device
// that should be running it asks one question, "is its agent connected and on
// the master's build?", and if not it runs the install script, which is safe
// to repeat. That one action repairs a crash, a reboot, a wiped install
// directory, an old build and an agent the master refused as incompatible.

const (
	lifecycleInterval = 15 * time.Second
	// lifecycleGrace is how long a device may be disconnected before the
	// master steps in. Agents reconnect by themselves within seconds after a
	// network blip or a master restart, and must be left alone to do so.
	lifecycleGrace      = 45 * time.Second
	lifecycleMinBackoff = time.Minute
	lifecycleMaxBackoff = 15 * time.Minute
	// agentConnectWait is how long a first install may take to produce a device
	// and a live stream before the deployment is recorded as not connected.
	agentConnectWait = 20 * time.Second
)

type lifecycle struct {
	tower *Tower

	mu     sync.Mutex
	states map[string]*deviceState // by deployment ID
}

type deviceState struct {
	offlineSince time.Time
	nextTry      time.Time
	failures     int
	busy         bool
	lastReason   string
}

func newLifecycle(tower *Tower) *lifecycle {
	return &lifecycle{tower: tower, states: make(map[string]*deviceState)}
}

func (l *lifecycle) loop() {
	ticker := time.NewTicker(lifecycleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-l.tower.stop:
			return
		case <-ticker.C:
			l.tick(time.Now())
		}
	}
}

func (l *lifecycle) tick(now time.Time) {
	t := l.tower
	deployments, err := t.fleetSvc.ListDeployments()
	if err != nil {
		logger.Warn("lifecycle: cannot list deployments: %v", err)
		return
	}

	seen := make(map[string]bool, len(deployments))
	for i := range deployments {
		deployment := deployments[i]
		seen[deployment.ID] = true
		if deployment.Status == fleet.DeployStopped {
			continue // stopped on purpose; leave it alone
		}
		// A first install whose agent never enrolled has an empty DeviceID.
		// It goes through the same grace/backoff path as any other offline
		// device: one general repair, not a permanent "failed" state that
		// needs a person to click again.
		connected := deployment.DeviceID != "" && t.agentService.Connected(deployment.DeviceID)

		l.mu.Lock()
		state := l.states[deployment.ID]
		if state == nil {
			// A master that just started treats every device as freshly
			// disconnected, which gives agents the grace period to return.
			state = &deviceState{}
			l.states[deployment.ID] = state
		}
		outdated := connected && t.agentOutdated(deployment.DeviceID)
		idle := true
		if outdated {
			count, err := t.agentService.ActiveBlockingJobs(deployment.DeviceID)
			if err != nil {
				logger.Warn("lifecycle: cannot count jobs on %s: %v", deployment.Name, err)
				idle = false // never reinstall over jobs we failed to count
			} else {
				idle = count == 0
			}
		}
		// decide takes connected, outdated, idle in that order. It marks the
		// state busy whenever it returns a reason, so only one install can be
		// in flight for a device at a time.
		reason := state.decide(now, connected, outdated, idle)
		shouldInstall := reason != ""
		l.mu.Unlock()

		if connected && !shouldInstall && deployment.Status != fleet.DeployRunning {
			_ = t.fleetSvc.SetDeploymentRunning(deployment.ID, deployment.RemotePID)
		}
		if shouldInstall {
			attrs := []any{"deployment", deployment.ID, "name", deployment.Name, "host", deployment.Host, "reason", reason}
			if deployment.DeviceID != "" {
				attrs = append(attrs, logger.KeyDevice, deployment.DeviceID)
			}
			slog.InfoContext(context.Background(), "lifecycle: installing agent", attrs...)
			go routine.SafeWrap(func() { _, _ = l.install(&deployment, false, true) })
		}
	}

	l.mu.Lock()
	for id := range l.states {
		if !seen[id] {
			delete(l.states, id)
		}
	}
	l.mu.Unlock()
}

// Install runs the install script for one deployment right now, as asked for
// by a person. force restarts the agent even if nothing changed.
func (l *lifecycle) Install(deployment *fleet.Deployment, force bool) (provisioning.Result, error) {
	l.mu.Lock()
	state := l.states[deployment.ID]
	if state == nil {
		state = &deviceState{}
		l.states[deployment.ID] = state
	}
	if state.busy {
		l.mu.Unlock()
		return provisioning.Result{}, fmt.Errorf("an install is already running on %s", deployment.Name)
	}
	state.busy = true
	l.mu.Unlock()
	return l.install(deployment, force, false)
}

// install does the work; the caller has already marked the state busy.
func (l *lifecycle) install(deployment *fleet.Deployment, force, automatic bool) (provisioning.Result, error) {
	t := l.tower
	timeout := t.deployTimeout()
	ctx, cancel := context.WithTimeout(t.ctx, timeout)
	defer cancel()

	// Always release the busy flag, including when a recovered panic ends this
	// goroutine early. Otherwise decide() never offers this device for repair
	// again. The normal path reaches this same code at function exit.
	defer func() {
		now := time.Now()
		l.mu.Lock()
		state := l.states[deployment.ID]
		if state == nil {
			state = &deviceState{}
			l.states[deployment.ID] = state
		}
		state.busy = false
		// Back off whether or not the script succeeded: success only counts once
		// the agent connects, which resets all of this.
		state.failures++
		backoff := lifecycleMinBackoff << min(state.failures-1, 8)
		if backoff > lifecycleMaxBackoff {
			backoff = lifecycleMaxBackoff
		}
		state.nextTry = now.Add(backoff)
		state.offlineSince = now
		l.mu.Unlock()
	}()

	statusAtStart := deployment.Status
	target, targetErr := t.deploymentTarget(deployment)
	var result provisioning.Result
	var err error
	if targetErr != nil {
		err = targetErr
	} else {
		result, err = t.installer.Install(ctx, target, force)
	}

	message := ""
	code := ""
	switch {
	case err != nil:
		message = err.Error()
		code = errcode.Of(err)
		if code == "" {
			code = errcode.DeployFailed
		}
	case deployment.DeviceID == "":
		// A first install has no device to watch yet. Success is only known
		// once the new agent has enrolled and attached its stream.
		deviceID, connected := l.waitForConnect(deployment.ID)
		if connected {
			deployment.DeviceID = deviceID
		} else {
			message = fmt.Sprintf("agent installed but not connected to the master after %s", agentConnectWait)
			code = errcode.AgentNotConnected
			if rejected := t.agentService.Rejection(deployment.Name); rejected != "" {
				message = "the master refused the agent: " + rejected
				code = errcode.AgentRejected
			}
		}
	case automatic && !result.Started:
		// The agent process is alive on the device yet has no connection.
		masterURL, _ := t.agentGRPCURL()
		message = fmt.Sprintf("the agent is running on the device but has not connected to the master at %s; check that the device can reach that address", masterURL)
		code = errcode.AgentNotConnected
		if rejected := t.agentService.Rejection(deployment.Name); rejected != "" {
			message = "the master refused the agent: " + rejected
			code = errcode.AgentRejected
		}
	}

	// When an install succeeded but the agent never connected, read the
	// device side of the failure so the dashboard can show why. A collection
	// that fails never erases a previously good bundle.
	if err == nil && message != "" && targetErr == nil {
		evidence := t.installer.CollectConnectEvidence(ctx, target)
		if diag, mErr := json.Marshal(evidence); mErr == nil {
			previous := ""
			if existing, gErr := t.fleetSvc.GetDeployment(deployment.ID); gErr == nil && existing != nil {
				previous = existing.ConnectDiag
			}
			if sErr := t.fleetSvc.SetDeploymentConnectDiag(deployment.ID, keepConnectDiag(previous, string(diag))); sErr != nil {
				logger.Warn("lifecycle: cannot record connect evidence for %s: %v", deployment.Name, sErr)
			}
		}
	}
	// A Stop clicked while the install was running wins. Do not overwrite it
	// with "running" (or "failed"), and stop the agent the install just started.
	// A Start from an already-stopped deployment is not a Stop race: it must be
	// allowed to set the status to running.
	current, statusErr := t.fleetSvc.GetDeployment(deployment.ID)
	if statusErr == nil && current.Status == fleet.DeployStopped && statusAtStart != fleet.DeployStopped {
		if err == nil && targetErr == nil {
			stopCtx, stopCancel := context.WithTimeout(t.ctx, 30*time.Second)
			if _, stopErr := t.installer.Stop(stopCtx, target); stopErr != nil {
				logger.Warn("lifecycle: could not stop the agent installed on %s: %v", deployment.Name, stopErr)
			}
			stopCancel()
		}
		logger.Info("lifecycle: %s was stopped while installing; keeping it stopped", deployment.Name)
		return result, nil
	}

	now := time.Now()
	if message != "" {
		level := l.messageLevel(deployment.ID, message)
		attrs := []any{"deployment", deployment.ID, "name", deployment.Name, "host", deployment.Host, "error", message, logger.KeyCode, code}
		if deployment.DeviceID != "" {
			attrs = append(attrs, logger.KeyDevice, deployment.DeviceID)
		}
		slog.Log(ctx, level, "lifecycle: agent did not connect", attrs...)
		if statusErr := t.fleetSvc.SetDeploymentStatus(deployment.ID, fleet.DeployFailed, message); statusErr != nil {
			logger.Warn("lifecycle: cannot record failure for %s: %v", deployment.Name, statusErr)
		}
		if deployment.DeviceID != "" && !t.agentService.Connected(deployment.DeviceID) {
			_ = t.fleetSvc.SetOffline(deployment.DeviceID, message, now)
		}
		if err == nil {
			err = errcode.New(code, message)
		}
		return result, err
	}
	if statusErr := t.fleetSvc.SetDeploymentRunning(deployment.ID, result.PID); statusErr != nil {
		logger.Warn("lifecycle: cannot record install for %s: %v", deployment.Name, statusErr)
	}
	l.mu.Lock()
	if state := l.states[deployment.ID]; state != nil {
		state.lastReason = ""
	}
	l.mu.Unlock()
	logger.Info("lifecycle: agent on %s (%s) is installed and running (pid %s, %s)", deployment.Name, deployment.Host, result.PID, result.Arch)
	return result, nil
}

// waitForConnect waits until a newly installed agent has registered (which
// links the deployment to a device) and attached its stream, or the wait runs
// out. It returns the device ID only when both have happened.
func (l *lifecycle) waitForConnect(deploymentID string) (string, bool) {
	deadline := time.Now().Add(agentConnectWait)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if id, ok := l.connectedDevice(deploymentID); ok {
			return id, true
		}
		if !time.Now().Before(deadline) {
			return "", false
		}
		select {
		case <-ticker.C:
		case <-l.tower.stop:
			return "", false
		}
	}
}

// messageLevel downgrades a repeated identical failure to debug so a device
// that keeps failing the same way does not flood the default log.
func (l *lifecycle) messageLevel(deploymentID, message string) slog.Level {
	l.mu.Lock()
	defer l.mu.Unlock()
	state := l.states[deploymentID]
	if state == nil {
		state = &deviceState{}
		l.states[deploymentID] = state
	}
	if state.lastReason == message {
		return slog.LevelDebug
	}
	state.lastReason = message
	return slog.LevelWarn
}

// keepConnectDiag picks the bundle to store. A freshly collected bundle wins
// unless it only reports that the collection itself failed, in which case an
// older good bundle is kept instead.
func keepConnectDiag(previous, collected string) string {
	if collected == "" {
		return previous
	}
	var fresh provisioning.ConnectEvidence
	if err := json.Unmarshal([]byte(collected), &fresh); err != nil || fresh.CollectError == "" {
		return collected
	}
	var old provisioning.ConnectEvidence
	if err := json.Unmarshal([]byte(previous), &old); err == nil && old.CollectError == "" && (old.MasterURL != "" || old.LogTail != "") {
		return previous
	}
	return collected
}

func (l *lifecycle) connectedDevice(deploymentID string) (string, bool) {
	deployments, err := l.tower.fleetSvc.ListDeployments()
	if err != nil {
		logger.Warn("lifecycle: cannot check the connection of %s: %v", deploymentID, err)
		return "", false
	}
	for i := range deployments {
		if deployments[i].ID != deploymentID || deployments[i].DeviceID == "" {
			continue
		}
		if l.tower.agentService.Connected(deployments[i].DeviceID) {
			return deployments[i].DeviceID, true
		}
	}
	return "", false
}

// agentOutdated reports whether a connected agent runs a different build from
// the one the master would install on that device.
func (t *Tower) agentOutdated(deviceID string) bool {
	arch, hash, connected := t.agentService.Build(deviceID)
	if !connected || hash == "" {
		return false
	}
	build := t.dist.Build(arch)
	return build != nil && build.SHA256 != hash
}

func (t *Tower) deploymentTarget(deployment *fleet.Deployment) (provisioning.Target, error) {
	masterURL, err := t.agentGRPCURL()
	if err != nil {
		return provisioning.Target{}, err
	}
	return provisioning.Target{
		Name:    deployment.Name,
		Host:    deployment.Host,
		User:    deployment.User,
		SSHPort: deployment.SSHPort,
		// Always the master's current address, which may have changed since
		// the device was first deployed.
		MasterURL: masterURL,
		JoinToken: t.fleetSvc.JoinToken(),
		DeployID:  deployment.ID,
	}, nil
}

// decide updates the state for one look at a device and returns why the
// install script should run now, or "" to leave the device alone. When it
// returns a reason it has marked the state busy.
func (state *deviceState) decide(now time.Time, connected, outdated, idle bool) string {
	reason := ""
	switch {
	case state.busy:
	case connected && !outdated:
		state.offlineSince, state.nextTry, state.failures = time.Time{}, time.Time{}, 0
	case connected:
		// Replacing the agent ends its jobs, so wait until it is idle.
		if idle && !now.Before(state.nextTry) {
			reason = "its agent is not the master's build"
		}
	case state.offlineSince.IsZero():
		state.offlineSince = now
	case now.Sub(state.offlineSince) >= lifecycleGrace && !now.Before(state.nextTry):
		reason = "its agent is not connected"
	}
	if reason != "" {
		state.busy = true
	}
	return reason
}
