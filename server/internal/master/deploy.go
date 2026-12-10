package master

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/ss497254/gloski/internal/actions"
	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
	"github.com/ss497254/gloski/internal/master/agentstream"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/routine"
	"github.com/ss497254/gloski/internal/tailnet"
)

// deployHandlers owns the dependencies for deployment, remote agent lifecycle,
// diagnostics, tailnet peer discovery, and device action history/undo.
type deployHandlers struct {
	registry      *fleet.Registry
	installer     *provisioning.Installer
	lifecycle     *lifecycle
	actionStore   *actions.Store
	checkStore    *checks.Store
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
type deployRequest struct {
	Name    string `json:"name"`
	Host    string `json:"host"`
	User    string `json:"user"`
	SSHPort int    `json:"ssh_port"`
}

func (d *deployHandlers) handleTailnetPeers(w http.ResponseWriter, r *http.Request) {
	if !d.tailnetClient.Available() {
		httpapi.SuccessWithMessage(w, map[string]interface{}{
			"available": false,
			"error":     "tailscaled API is not reachable from the master",
			"peers":     []tailnet.Node{},
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	status, err := d.tailnetClient.Status(ctx)
	if err != nil {
		httpapi.SuccessWithMessage(w, map[string]interface{}{
			"available": false,
			"error":     err.Error(),
			"peers":     []tailnet.Node{},
		})
		return
	}

	httpapi.SuccessWithMessage(w, map[string]interface{}{
		"available":     true,
		"backend_state": status.BackendState,
		"self":          status.Self,
		"peers":         status.Peers,
	})
}

func (d *deployHandlers) handleDeployDevice(w http.ResponseWriter, r *http.Request) {
	if !d.installer.Available() {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.DeployNoBuilds, "the master has no agent builds to install; run 'make build' on the master")
		return
	}

	request, ok := decodeJSON[deployRequest](w, r, 1<<20)
	if !ok {
		return
	}

	// Agents speak gRPC. Derive the endpoint the master advertises instead of
	// using the browser origin, which points at the HTTP dashboard. An address
	// we cannot work out is an error, never 127.0.0.1 on a remote device.
	masterURL, err := d.agentGRPCURL()
	if err != nil {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.DeployNoMasterURL, err.Error())
		return
	}

	target := provisioning.Target{
		Name:      strings.TrimSpace(request.Name),
		Host:      strings.TrimSpace(request.Host),
		User:      strings.TrimSpace(request.User),
		SSHPort:   request.SSHPort,
		MasterURL: masterURL,
		JoinToken: d.registry.JoinToken(),
		DeployID:  uuid.NewString(),
	}
	if err := target.Validate(); err != nil {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.DeployInvalid, err.Error())
		return
	}

	now := time.Now().UTC()
	deployment := &fleet.Deployment{
		ID:        target.DeployID,
		Name:      target.Name,
		Host:      target.Host,
		User:      target.User,
		SSHPort:   target.SSHPort,
		MasterURL: target.MasterURL,
		Status:    fleet.DeployPending,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := d.registry.ReplaceDeployment(deployment); err != nil {
		httpapi.InternalError(w, "failed to record deployment", err.Error())
		return
	}

	go routine.SafeWrap(func() { _, _ = d.lifecycle.Install(deployment, false) })
	httpapi.SuccessWithMessage(w, deployment)
}

func (d *deployHandlers) handleListDeployments(w http.ResponseWriter, r *http.Request) {
	list, err := d.registry.ListDeployments()
	if err != nil {
		httpapi.InternalError(w, "failed to list deployments", err.Error())
		return
	}
	if list == nil {
		list = []fleet.Deployment{}
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"deployments": list})
}

func (d *deployHandlers) handleGetDeployment(w http.ResponseWriter, r *http.Request) {
	deployment, err := d.registry.GetDeployment(r.PathValue("id"))
	if err != nil {
		if errors.Is(err, fleet.ErrDeploymentNotFound) {
			httpapi.NotFound(w, "deployment not found")
			return
		}
		httpapi.InternalError(w, "failed to get deployment", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, deployment)
}

var (
	errStopUnreachable = errors.New("the device is offline and was not installed over SSH, so the master cannot reach it")
	errNotDeployed     = errors.New("the master has no SSH details for this device")
)

func (d *deployHandlers) handleStartDevice(w http.ResponseWriter, r *http.Request) {
	d.installNow(w, r, false)
}

// handleTrustHost accepts a device's new SSH host key, then installs again.
func (d *deployHandlers) handleTrustHost(w http.ResponseWriter, r *http.Request) {
	d.installNow(w, r, true)
}

// installNow runs the install script on a device at a person's request. It
// starts a stopped agent, restarts a running one, and replaces a broken one.
func (d *deployHandlers) installNow(w http.ResponseWriter, r *http.Request, trustHost bool) {
	device, err := d.registry.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	if device.Deploy == nil {
		httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.NotDeployed, errNotDeployed.Error())
		return
	}

	from := device.Deploy.Status
	kind := actions.KindAgentRestart
	if from == fleet.DeployStopped {
		kind = actions.KindAgentStart
	}
	if trustHost {
		kind = actions.KindTrustHost
	}
	result, err := d.installDevice(r.Context(), device, trustHost)
	to := fleet.DeployRunning
	if err == nil {
		// A Stop that landed during the install keeps its status; report what
		// really happened instead of claiming the agent is running.
		if updated, getErr := d.registry.Get(device.ID); getErr == nil && updated.Deploy != nil {
			to = updated.Deploy.Status
		}
	}
	d.recordAction(device.ID, actions.Action{
		Kind: kind, Target: "agent", From: from, To: to, Undoable: !trustHost,
	}, err)
	if err != nil {
		httpapi.ErrorWithCode(w, http.StatusInternalServerError, deployErrorCode(err), "failed to install the agent: "+err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"pid": result.PID, "status": to})
}

// installDevice does the work for start, restart, trust-host and undo. The
// caller has already checked that the device has SSH details.
func (d *deployHandlers) installDevice(ctx context.Context, device *fleet.Device, trustHost bool) (provisioning.Result, error) {
	if device.Deploy == nil {
		return provisioning.Result{}, errNotDeployed
	}
	if trustHost {
		if err := d.installer.ForgetHost(device.Deploy.Host, device.Deploy.SSHPort); err != nil {
			return provisioning.Result{}, fmt.Errorf("failed to forget the old host key: %w", err)
		}
	}
	return d.lifecycle.Install(device.Deploy, true)
}

func (d *deployHandlers) handleStopDevice(w http.ResponseWriter, r *http.Request) {
	device, err := d.registry.Get(r.PathValue("id"))
	if err != nil {
		httpapi.NotFound(w, "device not found")
		return
	}
	from := ""
	if device.Deploy != nil {
		from = device.Deploy.Status
	}
	stopped, err := d.stopDevice(r.Context(), device)
	d.recordAction(device.ID, actions.Action{
		Kind: actions.KindAgentStop, Target: "agent", From: from, To: fleet.DeployStopped, Undoable: from != "",
	}, err)
	if err != nil {
		if errors.Is(err, errStopUnreachable) {
			httpapi.ErrorWithCode(w, http.StatusBadRequest, errcode.NotDeployed, err.Error())
		} else {
			httpapi.ErrorWithCode(w, http.StatusInternalServerError, deployErrorCode(err), "failed to stop agent: "+err.Error())
		}
		return
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"stopped": stopped, "status": fleet.DeployStopped})
}

// stopDevice is shared by the stop handler and undo. A connected agent is told
// to exit; SSH is the way in when it is not. Marking the deployment stopped is
// what keeps the lifecycle loop from starting it again.
func (d *deployHandlers) stopDevice(ctx context.Context, device *fleet.Device) (bool, error) {
	target, targetErr := d.deviceTarget(device.ID)
	stopped := false
	if err := d.agentService.Shutdown(ctx, device.ID, agentstream.ShutdownExit); err == nil {
		stopped = true
	} else if targetErr != nil {
		return false, errStopUnreachable
	} else {
		stopCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		var err error
		stopped, err = d.installer.Stop(stopCtx, target)
		if err != nil {
			// The owner asked it to stop. If SSH cannot reach a powered-off
			// device, keep the stopped status so the lifecycle does not start
			// reinstalling it; report the SSH failure to the person instead.
			if statusErr := d.registry.SetDeploymentStopped(target.DeployID); statusErr != nil {
				logger.Warn("Failed to keep deployment %s stopped: %v", target.DeployID, statusErr)
			}
			_ = d.registry.SetOffline(device.ID, "stopped by owner; the agent could not be reached over SSH", time.Now().UTC())
			return false, fmt.Errorf("agent could not be reached to stop it: %w", err)
		}
	}
	if targetErr == nil {
		if err := d.registry.SetDeploymentStopped(target.DeployID); err != nil {
			logger.Warn("Failed to update deployment %s: %v", target.DeployID, err)
		}
	}
	// The agent is gone; drop its stream now instead of waiting for TCP to notice.
	d.agentService.Disconnect(device.ID)
	_ = d.registry.SetOffline(device.ID, "stopped by owner", time.Now().UTC())
	return stopped, nil
}

// recordAction never fails the user's action: the change already happened,
// and a full database must not turn a successful start into an error.
func (d *deployHandlers) recordAction(deviceID string, action actions.Action, err error) {
	action.DeviceID = deviceID
	action.Result = actions.ResultOK
	if err != nil {
		action.Result = actions.ResultFailed
		action.Error = err.Error()
	}
	if recordErr := d.actionStore.Record(d.ctx, action); recordErr != nil {
		logger.Warn("Failed to record action on %s: %v", deviceID, recordErr)
	}
}

func (d *deployHandlers) deviceTarget(deviceID string) (provisioning.Target, error) {
	device, err := d.registry.Get(deviceID)
	if err != nil {
		return provisioning.Target{}, err
	}
	if device.DeployID == "" || device.Deploy == nil {
		return provisioning.Target{}, errNotDeployed
	}

	deployment := device.Deploy
	return provisioning.Target{
		Name:      device.Name,
		Host:      deployment.Host,
		User:      deployment.User,
		SSHPort:   deployment.SSHPort,
		MasterURL: deployment.MasterURL,
		JoinToken: d.registry.JoinToken(),
		DeployID:  deployment.ID,
	}, nil
}

// deployErrorCode names a failed install or stop: the code the SSH layer or
// lifecycle attached, else a plain deploy failure.
func deployErrorCode(err error) string {
	if code := errcode.Of(err); code != "" {
		return code
	}
	return errcode.DeployFailed
}
