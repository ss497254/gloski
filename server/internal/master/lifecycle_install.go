package master

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/provisioning"
)

// Running the install script for one deployment: the manual Install, the
// automatic install from the lifecycle tick, outcome classification, and
// connect-evidence capture. The tick loop and deviceState.decide live in
// lifecycle.go.

// Install runs the install script for one deployment right now, as asked for
// by a person. force restarts the agent even if nothing changed.
// stateFor returns the lifecycle state for a deployment, creating an empty
// one on first sight. An empty state is the right start: a master that just
// started treats every device as freshly disconnected, which gives agents
// the grace period to return. Caller must hold l.mu.
func (l *lifecycle) stateFor(id string) *deviceState {
	state := l.states[id]
	if state == nil {
		state = &deviceState{}
		l.states[id] = state
	}
	return state
}

func (l *lifecycle) Install(deployment *fleet.Deployment, force bool) (provisioning.Result, error) {
	l.mu.Lock()
	state := l.stateFor(deployment.ID)
	if state.busy {
		l.mu.Unlock()
		return provisioning.Result{}, fmt.Errorf("an install is already running on %s", deployment.Name)
	}
	state.busy = true
	l.mu.Unlock()
	return l.install(deployment, force, false)
}

// finishInstallAttempt clears the busy flag after an install attempt and
// backs the device off before the next automatic try. It runs whether or not
// the script succeeded: success only counts once the agent connects, which
// resets all of this. Deferred so a recovered panic still releases the flag;
// otherwise decide() would never offer this device for repair again.
func (l *lifecycle) finishInstallAttempt(deploymentID string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	state := l.stateFor(deploymentID)
	state.busy = false
	state.failures++
	backoff := lifecycleMinBackoff << min(state.failures-1, 8)
	if backoff > lifecycleMaxBackoff {
		backoff = lifecycleMaxBackoff
	}
	state.nextTry = now.Add(backoff)
	state.offlineSince = now
}

// refusalMessage returns the recorded reason the master refused this device's
// agent (for example a stale join token), or "" when it was not refused.
func (t *Tower) refusalMessage(name string) string {
	if rejected := t.agentService.Rejection(name); rejected != "" {
		return "the master refused the agent: " + rejected
	}
	return ""
}

// installOutcome classifies an install attempt into the failure message and
// code to record, or ("", "") when the agent is up. A first install sets
// deployment.DeviceID once the new agent enrolls.
func (l *lifecycle) installOutcome(deployment *fleet.Deployment, result provisioning.Result, err error, automatic bool) (message, code string) {
	t := l.tower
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
			if refusal := t.refusalMessage(deployment.Name); refusal != "" {
				message, code = refusal, errcode.AgentRejected
			}
		}
	case automatic && !result.Started:
		// The agent process is alive on the device yet has no connection.
		masterURL, _ := t.agentGRPCURL()
		message = fmt.Sprintf("the agent is running on the device but has not connected to the master at %s; check that the device can reach that address", masterURL)
		code = errcode.AgentNotConnected
		if refusal := t.refusalMessage(deployment.Name); refusal != "" {
			message, code = refusal, errcode.AgentRejected
		}
	}
	return message, code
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
	defer l.finishInstallAttempt(deployment.ID)

	statusAtStart := deployment.Status
	target, targetErr := t.deploymentTarget(deployment)
	var result provisioning.Result
	var err error
	if targetErr != nil {
		err = targetErr
	} else {
		result, err = t.installer.Install(ctx, target, force)
	}

	message, code := l.installOutcome(deployment, result, err, automatic)

	// When an install succeeded but the agent never connected, read the
	// device side of the failure so the dashboard can show why. A collection
	// that fails never erases a previously good bundle.
	if err == nil && message != "" && targetErr == nil {
		evidence := t.installer.CollectConnectEvidence(ctx, target)
		if diag, mErr := json.Marshal(evidence); mErr == nil {
			previous := ""
			if existing, gErr := t.registry.GetDeployment(deployment.ID); gErr == nil && existing != nil {
				previous = existing.ConnectDiag
			}
			if sErr := t.registry.SetDeploymentConnectDiag(deployment.ID, keepConnectDiag(previous, string(diag))); sErr != nil {
				logger.Warn("lifecycle: cannot record connect evidence for %s: %v", deployment.Name, sErr)
			}
		}
	}
	// A Stop clicked while the install was running wins. Do not overwrite it
	// with "running" (or "failed"), and stop the agent the install just started.
	// A Start from an already-stopped deployment is not a Stop race: it must be
	// allowed to set the status to running.
	current, statusErr := t.registry.GetDeployment(deployment.ID)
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
		if statusErr := t.registry.SetDeploymentStatus(deployment.ID, fleet.DeployFailed, message); statusErr != nil {
			logger.Warn("lifecycle: cannot record failure for %s: %v", deployment.Name, statusErr)
		}
		if deployment.DeviceID != "" && !t.agentService.Connected(deployment.DeviceID) {
			_ = t.registry.SetOffline(deployment.DeviceID, message, now)
		}
		if err == nil {
			err = errcode.New(code, message)
		}
		return result, err
	}
	if statusErr := t.registry.SetDeploymentRunning(deployment.ID, result.PID); statusErr != nil {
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
