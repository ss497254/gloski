package master

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/provisioning"
	"github.com/ss497254/gloski/internal/tailnet"
)

// The access check logs in to every deployed device over SSH, so it never runs
// on a page load: POST runs it, GET returns the last result with its time.
const (
	accessCheckTimeout     = 25 * time.Second
	accessCheckConcurrency = 4
	// A second POST within this window returns the result just produced.
	accessFreshFor = 5 * time.Second
)

// deviceAccess is whether the master could repair one device right now: reach
// it over SSH, log in, and write the install directory.
type deviceAccess struct {
	DeviceID  string         `json:"device_id"`
	Device    string         `json:"device"`
	Status    string         `json:"status"`
	Checks    []selfTestLine `json:"checks"`
	CheckedAt *time.Time     `json:"checked_at,omitempty"`
}

// accessReport is the /health access section. Master holds the Tailscale
// checks the device checks depend on, so a down tailnet hides the SSH
// failures it causes.
type accessReport struct {
	Master    []selfTestLine `json:"master"`
	Devices   []deviceAccess `json:"devices"`
	CheckedAt *time.Time     `json:"checked_at,omitempty"`
}

func (d *deployHandlers) handleGetAccess(w http.ResponseWriter, r *http.Request) {
	report, err := d.accessReport()
	if err != nil {
		httpapi.InternalError(w, "failed to list devices", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, report)
}

func (d *deployHandlers) handleCheckAccess(w http.ResponseWriter, r *http.Request) {
	if err := d.runAccessChecks(r.Context()); err != nil {
		httpapi.InternalError(w, "failed to check device access", err.Error())
		return
	}
	report, err := d.accessReport()
	if err != nil {
		httpapi.InternalError(w, "failed to list devices", err.Error())
		return
	}
	httpapi.SuccessWithMessage(w, report)
}

// accessReport lists every device with its last cached result. Devices the
// master cannot reach over SSH by design say so instead of showing nothing.
func (d *deployHandlers) accessReport() (accessReport, error) {
	devices, err := d.registry.List()
	if err != nil {
		return accessReport{}, err
	}
	d.accessMu.Lock()
	cached := d.access
	d.accessMu.Unlock()

	report := accessReport{Master: []selfTestLine{}, Devices: []deviceAccess{}}
	var latest time.Time
	var master []selfTestLine
	for i := range devices {
		device := &devices[i]
		entry, ok := cached[device.ID]
		switch {
		case device.Master:
			entry = skippedAccess(device, "The master's own device; its agent runs beside the master, so no SSH is needed.")
		case device.Deploy == nil:
			entry = skippedAccess(device, "Not deployed by the master, so the master has no SSH details for it.")
		case !ok:
			entry = deviceAccess{DeviceID: device.ID, Device: device.Name, Status: diagSkipped, Checks: []selfTestLine{}}
		}
		if entry.CheckedAt != nil && entry.CheckedAt.After(latest) {
			latest = *entry.CheckedAt
		}
		report.Devices = append(report.Devices, entry)
	}
	if prior, ok := cached[""]; ok {
		master = prior.Checks
	}
	if master != nil {
		report.Master = master
	}
	if !latest.IsZero() {
		report.CheckedAt = &latest
	}
	sort.SliceStable(report.Devices, func(i, j int) bool { return report.Devices[i].Device < report.Devices[j].Device })
	return report, nil
}

func skippedAccess(device *fleet.Device, summary string) deviceAccess {
	return deviceAccess{
		DeviceID: device.ID,
		Device:   device.Name,
		Status:   diagSkipped,
		Checks: []selfTestLine{{
			Key: "ssh", Section: device.Name, Title: "SSH access", Status: diagSkipped, Summary: summary,
		}},
	}
}

// runAccessChecks checks every deployed device, a few at a time, and caches
// the results. The master's Tailscale state is checked once and stored under
// the empty device ID, so dependencies resolve across both.
func (d *deployHandlers) runAccessChecks(ctx context.Context) error {
	d.accessRunMu.Lock()
	defer d.accessRunMu.Unlock()
	d.accessMu.Lock()
	if prior, ok := d.access[""]; ok && prior.CheckedAt != nil && time.Since(*prior.CheckedAt) < accessFreshFor {
		d.accessMu.Unlock()
		return nil
	}
	d.accessMu.Unlock()

	devices, err := d.registry.List()
	if err != nil {
		return err
	}
	master := tailscaleLines(ctx, d.tailnetClient, d.agentOverride())
	var peers []tailnet.Node
	if d.tailnetClient != nil && d.tailnetClient.Available() {
		waitCtx, cancel := context.WithTimeout(ctx, diagnoseTailnetWait)
		if status, err := d.tailnetClient.Status(waitCtx); err == nil {
			peers = status.Peers
		}
		cancel()
	}

	results := map[string]deviceAccess{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, accessCheckConcurrency)
	for i := range devices {
		device := devices[i]
		if device.Master || device.Deploy == nil {
			continue
		}
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			checkCtx, cancel := context.WithTimeout(ctx, accessCheckTimeout)
			defer cancel()
			entry := d.checkDeviceAccess(checkCtx, &device, peers)
			mu.Lock()
			results[device.ID] = entry
			mu.Unlock()
		}()
	}
	wg.Wait()

	// Resolve dependencies across the master's lines and each device's.
	for id, entry := range results {
		combined := append(append([]selfTestLine{}, master...), entry.Checks...)
		applyDependencies(combined)
		entry.Checks = combined[len(master):]
		entry.Status = selfTestStatus(entry.Checks)
		results[id] = entry
	}
	now := time.Now().UTC()
	results[""] = deviceAccess{Checks: master, CheckedAt: &now}

	d.accessMu.Lock()
	d.access = results
	d.accessMu.Unlock()
	return nil
}

// agentOverride returns the explicit agent URL, which tells whether the
// master relies on Tailscale for its own address.
func (d *deployHandlers) agentOverride() string {
	if d.agentURLOverride == nil {
		return ""
	}
	return d.agentURLOverride()
}

// checkDeviceAccess walks the links the master needs to repair a device:
// the tailnet peer, the SSH port, the login, the user and the install
// directory. A link that fails leaves the later ones skipped.
func (d *deployHandlers) checkDeviceAccess(ctx context.Context, device *fleet.Device, peers []tailnet.Node) deviceAccess {
	now := time.Now().UTC()
	entry := deviceAccess{DeviceID: device.ID, Device: device.Name, CheckedAt: &now, Checks: []selfTestLine{}}
	add := func(line selfTestLine) {
		line.Section = device.Name
		entry.Checks = append(entry.Checks, line)
	}
	deployment := device.Deploy
	target := provisioning.Target{
		Name: device.Name, Host: deployment.Host, User: deployment.User, SSHPort: deployment.SSHPort,
	}
	if err := target.ValidateSSH(); err != nil {
		add(selfTestLine{
			Key: "ssh", Title: "SSH port", Status: diagCritical, Code: errcode.DeployInvalid, Severity: severityCritical,
			Summary: "The master's SSH details for this device are invalid.",
			Detail:  err.Error(),
			Advice:  "Remove the device and deploy it again from the dashboard.",
			Action:  navigateAction("Open devices", "/devices"),
		})
		return entry
	}

	// On the tailnet, SSH goes through Tailscale: a down tailnet or an offline
	// peer is the cause, not the SSH port.
	sshParent := ""
	peer, found := findTailnetPeer(peers, target.Host)
	if found || looksLikeTailnetHost(target.Host) {
		sshParent = errcode.TailscaleDown
	}
	if found {
		line := selfTestLine{
			Key: "tailnet-peer", Title: "Tailnet peer", Code: errcode.TailnetPeerOffline,
			Severity: severityCritical, DependsOn: errcode.TailscaleDown,
		}
		if peer.Online {
			line.Status = diagOK
			line.Summary = fmt.Sprintf("Tailscale sees %s online.", peerLabel(peer))
		} else {
			line.Status = diagCritical
			line.Summary = fmt.Sprintf("Tailscale sees %s but it is offline.", peerLabel(peer))
			line.Advice = "Power the device on and check that Tailscale runs on it."
			line.Action = logsAction("View logs", errcode.TailnetPeerOffline)
		}
		add(line)
		sshParent = errcode.TailnetPeerOffline
	}

	addr := net.JoinHostPort(target.Host, strconv.Itoa(target.SSHPort))
	reach := selfTestLine{
		Key: "ssh", Title: "SSH port", Code: errcode.SSHUnreachable, Severity: severityCritical, DependsOn: sshParent,
	}
	if err := dialSSH(ctx, addr); err != nil {
		reach.Status = diagCritical
		reach.Summary = fmt.Sprintf("The master cannot open a TCP connection to %s.", addr)
		reach.Detail = err.Error()
		reach.Advice = "Check that the device is on and on the network, and that sshd (or Tailscale SSH) is running."
		reach.Action = logsAction("View logs", errcode.SSHUnreachable)
		if strings.Contains(err.Error(), "connection refused") {
			reach.Advice = "The device answered but refused the connection; check that sshd listens on this port."
		}
		add(reach)
		skipAccessAfter(add, "the SSH port is unreachable")
		entry.Status = selfTestStatus(entry.Checks)
		return entry
	}
	reach.Status = diagOK
	reach.Summary = fmt.Sprintf("%s accepts TCP connections.", addr)
	add(reach)

	login := selfTestLine{
		Key: "login", Title: "SSH login", Code: errcode.SSHAuthFailed, Severity: severityCritical, DependsOn: errcode.SSHUnreachable,
	}
	state, err := d.installer.Access(ctx, target)
	if err != nil && state.Auth == "" {
		login.Status = diagCritical
		if code := errcode.Of(err); code != "" {
			login.Code = code
		}
		login.Summary = fmt.Sprintf("The master cannot log in to %s over SSH.", addr)
		login.Detail = err.Error()
		login.Advice = sshLoginAdvice(target, err)
		if strings.Contains(login.Advice, "Trust new key") {
			login.Action = deviceAction(actionDeviceTrust, "Trust new key", device.ID)
		} else {
			login.Action = deviceAction(actionDeviceDiagnose, "Diagnose", device.ID)
		}
		add(login)
		skipAccessAfter(add, "SSH login failed")
		entry.Status = selfTestStatus(entry.Checks)
		return entry
	}
	login.Status = diagOK
	login.Summary = fmt.Sprintf("Logged in as %s with %s.", targetUser(target), state.Auth)
	add(login)

	if err != nil {
		add(selfTestLine{
			Key: "user", Title: "Agent user", Status: diagWarning, Code: errcode.DeployFailed, Severity: severityWarning,
			Summary: "The master logged in but could not run its check script.",
			Detail:  err.Error(),
			Advice:  "Check that the device has a POSIX shell (sh) for this user.",
			Action:  logsAction("View logs", errcode.DeployFailed),
		})
		entry.Status = selfTestStatus(entry.Checks)
		return entry
	}

	user := selfTestLine{Key: "user", Title: "Agent user", Code: errcode.AgentNotRoot, Severity: severityInfo, Status: diagOK}
	if state.Root {
		user.Summary = "The agent runs as root and can reach every file and process."
	} else {
		name := state.User
		if name == "" {
			name = targetUser(target)
		}
		user.Summary = fmt.Sprintf("The agent runs as %s, not root: files and processes outside that user's reach are not visible.", name)
	}
	add(user)

	dir := selfTestLine{
		Key: "install-dir", Title: "Install directory", Code: errcode.InstallDirNotWritable, Severity: severityCritical,
	}
	if state.DirWritable {
		dir.Status = diagOK
		dir.Summary = fmt.Sprintf("%s can write %s, so the agent can be installed.", state.User, target.RemoteBase)
		if state.Dir != target.RemoteBase {
			dir.Detail = fmt.Sprintf("%s does not exist yet; its parent %s is writable.", target.RemoteBase, state.Dir)
		}
	} else {
		dir.Status = diagCritical
		dir.Summary = fmt.Sprintf("%s cannot write %s, so the agent cannot be installed or repaired.", state.User, state.Dir)
		dir.Advice = fmt.Sprintf("Fix the permissions of %s on the device (or remove a leftover owned by another user).", state.Dir)
		dir.Action = logsAction("View logs", errcode.InstallDirNotWritable)
	}
	add(dir)
	entry.Status = selfTestStatus(entry.Checks)
	return entry
}

func skipAccessAfter(add func(selfTestLine), reason string) {
	for _, step := range []struct{ key, title string }{
		{"login", "SSH login"}, {"user", "Agent user"}, {"install-dir", "Install directory"},
	} {
		add(selfTestLine{Key: step.key, Title: step.title, Status: diagSkipped, Summary: "Not checked: " + reason + "."})
	}
}

// tailnetPrefixes are Tailscale's address ranges: 100.64.0.0/10 and its IPv6
// ULA range.
var tailnetPrefixes = func() []*net.IPNet {
	var nets []*net.IPNet
	for _, cidr := range []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"} {
		_, network, _ := net.ParseCIDR(cidr)
		nets = append(nets, network)
	}
	return nets
}()

// looksLikeTailnetHost recognises a tailnet address or MagicDNS name when the
// master cannot ask tailscaled.
func looksLikeTailnetHost(host string) bool {
	host = strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if strings.HasSuffix(strings.ToLower(host), ".ts.net") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, network := range tailnetPrefixes {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
