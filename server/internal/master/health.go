package master

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/tailnet"
)

// Severities say how bad a check is when it fails. Info never changes the
// verdict; it only explains something worth knowing.
const (
	severityCritical = "critical"
	severityWarning  = "warning"
	severityInfo     = "info"
)

const healthTailnetWait = 3 * time.Second

// selfTestMeta gives each self-test line a stable code, a severity, a
// one-line "what to do" and the button that does it when it fails. Lines
// can still set their own.
var selfTestMeta = map[string]struct {
	code, severity, advice string
	action                 *healthAction
}{
	"database":    {errcode.DatabaseUnhealthy, severityCritical, "Stop the master and restore the latest backup with gloski -restore <snapshot>.", logsAction("View logs", errcode.DatabaseUnhealthy)},
	"data-dir":    {errcode.DataDirNotWritable, severityCritical, "Check the owner, permissions and free space of the data directory, then restart the master.", logsAction("View logs", errcode.DataDirNotWritable)},
	"join-token":  {errcode.JoinTokenMissing, severityCritical, "Restart the master; it writes the join token at startup.", logsAction("View logs", errcode.JoinTokenMissing)},
	"free-space":  {errcode.LowDiskSpace, severityCritical, "Free space on the disk that holds the data directory.", logsAction("View logs", errcode.LowDiskSpace)},
	"backups":     {errcode.BackupStale, severityWarning, "A fresh backup also proves the last one can be written.", &healthAction{Label: "Run maintenance & backup", Kind: actionMaintenanceRun}},
	"local-agent": {errcode.MasterAgentDown, severityCritical, "Restarting the master starts its own agent again.", logsAction("View logs", errcode.MasterAgentDown)},
	"builds":      {errcode.AgentBuildsMissing, severityWarning, "Rebuild the master with make build so it embeds every agent build.", navigateAction("View tower info", "/settings#tower-info")},
	"maintenance": {errcode.MaintenanceFailed, severityCritical, "Fix the error shown in the line above, then run it again.", &healthAction{Label: "Run maintenance & backup", Kind: actionMaintenanceRun}},
	"log":         {errcode.LogStoreUnavailable, severityWarning, "Check that logs.db in the data directory is writable, then restart the master.", logsAction("View logs", errcode.LogStoreUnavailable)},
	"agent-address": {errcode.AgentURLMissing, severityWarning,
		"Start Tailscale on the master, or set the remote agent URL.", settingAction("Edit agent address", "agent_grpc_url")},
}

func withSelfTestMeta(line selfTestLine) selfTestLine {
	meta, ok := selfTestMeta[line.Key]
	if !ok {
		return line
	}
	if line.Code == "" {
		line.Code = meta.code
	}
	if line.Severity == "" {
		line.Severity = meta.severity
	}
	if failing(line) {
		if line.Advice == "" {
			line.Advice = meta.advice
		}
		if line.Action == nil && meta.action != nil {
			action := *meta.action
			line.Action = &action
		}
	}
	return line
}

func failing(line selfTestLine) bool {
	return line.Status == diagWarning || line.Status == diagCritical
}

// applyDependencies marks each failing line whose parent (by depends_on,
// followed upwards) also fails. HiddenBy is the highest failing ancestor: the
// root cause the person should fix first. Lines are changed in place.
func applyDependencies(lines []selfTestLine) {
	parent := map[string]string{}
	failed := map[string]bool{}
	for _, line := range lines {
		if line.Code == "" {
			continue
		}
		if line.DependsOn != "" {
			parent[line.Code] = line.DependsOn
		}
		if failing(line) {
			failed[line.Code] = true
		}
	}
	for i := range lines {
		if !failing(lines[i]) {
			continue
		}
		root := ""
		seen := map[string]bool{lines[i].Code: true}
		for code := lines[i].DependsOn; code != "" && !seen[code]; code = parent[code] {
			seen[code] = true
			if failed[code] {
				root = code
			}
		}
		lines[i].HiddenBy = root
	}
}

// tailscaleLines checks Tailscale on the master: the interface, the local API
// and the MagicDNS name. With an explicit agent URL the master does not need
// Tailscale, so its absence is skipped rather than reported.
func tailscaleLines(ctx context.Context, client *tailnet.Client, override string) []selfTestLine {
	iface := selfTestLine{
		Key: "tailscale", Title: "Tailscale", Code: errcode.TailscaleDown, Severity: severityWarning,
	}
	present := false
	if found, err := lookupInterface("tailscale0"); err == nil && found != nil {
		present = true
		iface.Status = diagOK
		iface.Summary = "The tailscale0 interface is up on the master."
	} else if override != "" {
		iface.Status = diagSkipped
		iface.Summary = fmt.Sprintf("Tailscale is not running on the master; remote agents dial %s instead.", override)
	} else {
		iface.Status = diagWarning
		iface.Summary = "Tailscale is not running on the master (no tailscale0 interface)."
		iface.Detail = "Remote agents get their address from Tailscale, and SSH to tailnet devices goes through it."
		iface.Advice = "Start Tailscale on the master, or set the remote agent URL."
		iface.Action = copyAction("Copy: tailscale up", "tailscale up")
	}

	api := selfTestLine{
		Key: "tailscale-api", Title: "Tailscale local API", Code: errcode.TailscaleAPIUnreachable,
		Severity: severityWarning, DependsOn: errcode.TailscaleDown,
	}
	dns := selfTestLine{
		Key: "tailscale-dns", Title: "MagicDNS name", Code: errcode.TailscaleDNSUnknown,
		Severity: severityWarning, DependsOn: errcode.TailscaleAPIUnreachable,
	}
	if !present && override != "" {
		api.Status, api.Summary = diagSkipped, "Not checked: Tailscale is not in use."
		dns.Status, dns.Summary = diagSkipped, "Not checked: Tailscale is not in use."
		return []selfTestLine{iface, api, dns}
	}

	waitCtx, cancel := context.WithTimeout(ctx, healthTailnetWait)
	defer cancel()
	var self *tailnet.Node
	var apiErr error
	if !client.Available() {
		apiErr = fmt.Errorf("no tailscaled socket found")
	} else {
		self, apiErr = client.Self(waitCtx)
	}
	if apiErr != nil {
		api.Status = diagWarning
		api.Summary = "The master cannot read the tailnet from tailscaled."
		api.Detail = firstLine(apiErr.Error(), maxIssueDetail)
		api.Advice = "Check that tailscaled runs and that the master's user can read its socket (or set GLOSKI_TAILSCALE_SOCKET)."
		api.Action = logsAction("View logs", errcode.TailscaleAPIUnreachable)
		dns.Status, dns.Summary = diagSkipped, "Not checked: the tailnet API is not reachable."
		return []selfTestLine{iface, api, dns}
	}
	api.Status = diagOK
	api.Summary = "The master reads the tailnet from tailscaled."
	if socket := client.Socket(); socket != "" {
		api.Detail = socket
	}

	if name := tailnet.CleanDNSName(self.DNSName); name != "" {
		dns.Status = diagOK
		dns.Summary = fmt.Sprintf("The master's tailnet name is %s.", name)
	} else {
		dns.Status = diagWarning
		dns.Summary = "The master has no MagicDNS name; agents are given its tailnet IP instead."
		dns.Advice = "Turn on MagicDNS in the Tailscale admin console, or ignore this if the IP is stable."
		dns.Action = logsAction("View logs", errcode.TailscaleDNSUnknown)
	}
	return []selfTestLine{iface, api, dns}
}

func (d *dashboardHandlers) selfTestTailscale(ctx context.Context, add func(selfTestLine)) {
	if d.tailnetClient == nil {
		return
	}
	override := ""
	if d.agentOverride != nil {
		override = d.agentOverride()
	}
	for _, line := range tailscaleLines(ctx, d.tailnetClient, override) {
		add(line)
	}
}

// selfTestAgentURLLocal checks that the address given to agents leads back
// here: it resolves to an address the master listens on, on the agent port.
func (d *dashboardHandlers) selfTestAgentURLLocal(ctx context.Context, add func(selfTestLine)) {
	line := selfTestLine{
		Key: "agent-url-local", Title: "Agent address is this master", Code: errcode.AgentURLNotLocal,
		Severity: severityWarning, DependsOn: errcode.AgentURLMissing,
	}
	if d.agentURL == nil {
		return
	}
	advertised, err := d.agentURL()
	if err != nil {
		line.Status, line.Summary = diagSkipped, "Not checked: there is no agent address."
		add(line)
		return
	}
	parsed, err := url.Parse(advertised)
	if err != nil || parsed.Hostname() == "" {
		line.Status = diagWarning
		line.Summary = fmt.Sprintf("The agent address %q cannot be parsed.", advertised)
		line.Advice = "Fix the remote agent URL so agents can parse it."
		line.Action = settingAction("Edit agent address", "agent_grpc_url")
		add(line)
		return
	}
	host := parsed.Hostname()
	port := d.agentPort
	if port <= 0 {
		port = 9090
	}
	urlPort := parsed.Port()
	if urlPort == "" {
		urlPort = map[string]string{"https": "443"}[parsed.Scheme]
		if urlPort == "" {
			urlPort = "80"
		}
	}

	lookupCtx, cancel := context.WithTimeout(ctx, healthTailnetWait)
	defer cancel()
	ips, err := net.DefaultResolver.LookupIPAddr(lookupCtx, host)
	if err != nil {
		line.Status = diagWarning
		line.Summary = fmt.Sprintf("The agent address %s does not resolve from the master.", host)
		line.Detail = err.Error()
		line.Advice = "Check DNS for that name, or set the remote agent URL to an IP address."
		line.Action = settingAction("Edit agent address", "agent_grpc_url")
		add(line)
		return
	}
	bound := map[string]bool{}
	if d.agentAddrs != nil {
		for _, addr := range d.agentAddrs() {
			bound[addr] = true
		}
	}
	resolved := make([]string, 0, len(ips))
	local := false
	for _, ip := range ips {
		resolved = append(resolved, ip.IP.String())
		if bound[ip.IP.String()] {
			local = true
		}
	}
	listening := make([]string, 0, len(bound))
	for addr := range bound {
		listening = append(listening, addr)
	}
	switch {
	case urlPort != strconv.Itoa(port):
		line.Status = diagWarning
		line.Summary = fmt.Sprintf("Agents are told to dial port %s, but the master listens for agents on port %d.", urlPort, port)
		line.Advice = "Use port " + strconv.Itoa(port) + " in the remote agent URL, unless a proxy or NAT forwards it here."
		line.Action = settingAction("Edit agent address", "agent_grpc_url")
	case !local:
		line.Status = diagWarning
		line.Summary = fmt.Sprintf("%s resolves to %s, which is not an address the master listens on.", host, strings.Join(resolved, ", "))
		line.Detail = "Listening on " + strings.Join(listening, ", ") + "."
		line.Advice = "Point the remote agent URL at one of the master's addresses, unless a proxy or NAT forwards it here."
		line.Action = settingAction("Edit agent address", "agent_grpc_url")
	default:
		line.Status = diagOK
		line.Summary = fmt.Sprintf("%s resolves to an address the master listens on.", host)
	}
	add(line)
}

// selfTestSSHKey checks the configured deploy key. A key that cannot be read
// fails every deploy, including the key-less Tailscale SSH path.
func (d *dashboardHandlers) selfTestSSHKey(add func(selfTestLine)) {
	if d.installer == nil {
		return
	}
	line := selfTestLine{
		Key: "ssh-key", Title: "SSH key file", Code: errcode.SSHKeyUnreadable, Severity: severityCritical,
	}
	path := d.installer.KeyFile()
	if path == "" {
		line.Status = diagSkipped
		line.Summary = "No key file is set; the master offers ssh-agent and ~/.ssh keys, then key-less Tailscale SSH."
		add(line)
		return
	}
	if err := d.installer.CheckKeyFile(path); err != nil {
		line.Status = diagCritical
		line.Summary = "The SSH key file cannot be used, so every deploy and repair fails."
		line.Detail = err.Error()
		line.Advice = "Fix the file's permissions or path, or clear the SSH key file setting."
		line.Action = settingAction("Review SSH key file", "ssh_key_file")
		add(line)
		return
	}
	line.Status = diagOK
	line.Summary = fmt.Sprintf("The master can read the SSH key %s.", path)
	add(line)
}
