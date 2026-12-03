// Package provisioning installs and controls agents on remote machines over SSH.
// It uses x/crypto/ssh directly rather than the ssh or scp commands.
package provisioning

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"github.com/ss497254/gloski/internal/agentdist"
)

// defaultRemoteDir is a variable so tests can point the default at a temporary
// directory; production code never changes it.
var defaultRemoteDir = agentdist.DefaultDir

var (
	safeHost   = regexp.MustCompile(`^[A-Za-z0-9._:%\[\]-]+$`)
	safeUser   = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	safeRemote = regexp.MustCompile(`^/?(?:[A-Za-z0-9._-]+/)*[A-Za-z0-9._-]+$`)
)

// Target describes one remote agent deployment.
type Target struct {
	Name       string
	Host       string
	User       string
	SSHPort    int
	MasterURL  string
	JoinToken  string
	DeployID   string
	RemoteBase string
}

// Validate normalizes and checks a deployment target.
func (t *Target) Validate() error {
	if err := t.ValidateSSH(); err != nil {
		return err
	}
	if t.MasterURL == "" {
		return errors.New("master URL is required")
	}
	parsed, err := url.Parse(t.MasterURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("invalid master URL %q", t.MasterURL)
	}
	return nil
}

// ValidateSSH checks and fills in only what an SSH connection needs (host,
// user, port and install directory), for read-only checks that do not install.
func (t *Target) ValidateSSH() error {
	t.Host = strings.TrimSpace(t.Host)
	t.User = strings.TrimSpace(t.User)
	t.Name = strings.TrimSpace(t.Name)
	t.MasterURL = strings.TrimRight(strings.TrimSpace(t.MasterURL), "/")
	t.RemoteBase = strings.TrimSpace(t.RemoteBase)

	if t.Host == "" || !safeHost.MatchString(t.Host) || strings.HasPrefix(t.Host, "-") {
		return fmt.Errorf("invalid ssh host %q", t.Host)
	}
	if t.User != "" && (!safeUser.MatchString(t.User) || strings.HasPrefix(t.User, "-")) {
		return fmt.Errorf("invalid ssh user %q", t.User)
	}
	if t.SSHPort == 0 {
		t.SSHPort = 22
	}
	if t.SSHPort < 1 || t.SSHPort > 65535 {
		return fmt.Errorf("invalid ssh port %d", t.SSHPort)
	}
	if t.Name == "" {
		t.Name = t.Host
	}
	if t.RemoteBase == "" {
		t.RemoteBase = defaultRemoteDir
	}
	if !strings.HasPrefix(t.RemoteBase, "/") || !safeRemote.MatchString(strings.TrimPrefix(t.RemoteBase, "/")) {
		return fmt.Errorf("invalid remote directory %q", t.RemoteBase)
	}
	return nil
}

// Installer installs and controls agents over SSH. It runs the same install
// and uninstall scripts the master serves over HTTP.
type Installer struct {
	Dist          *agentdist.Dist
	KeyPassphrase string
	KnownHosts    string

	mu sync.Mutex // guards writes to the known-hosts file

	keyMu   sync.RWMutex
	keyFile string // optional private key; the Settings page can change it
}

// NewInstaller creates an agent installer. knownHosts should be a writable file that
// the master owns; unknown hosts are trusted on first use.
func NewInstaller(dist *agentdist.Dist, keyFile, knownHosts string) *Installer {
	return &Installer{Dist: dist, keyFile: keyFile, KnownHosts: knownHosts}
}

// KeyFile returns the configured private key path, or "" for the defaults
// (ssh-agent, ~/.ssh keys, then key-less Tailscale SSH).
func (i *Installer) KeyFile() string {
	i.keyMu.RLock()
	defer i.keyMu.RUnlock()
	return i.keyFile
}

// SetKeyFile changes the private key used for the next SSH connection.
func (i *Installer) SetKeyFile(path string) {
	i.keyMu.Lock()
	i.keyFile = path
	i.keyMu.Unlock()
}

// CheckKeyFile reports whether path holds a private key the master can use.
func (i *Installer) CheckKeyFile(path string) error {
	_, err := loadSigner(path, i.KeyPassphrase)
	return err
}

// Available reports whether there is an agent build to install.
func (i *Installer) Available() bool {
	return i != nil && i.Dist != nil && i.Dist.Available()
}

// Result describes a finished install.
type Result struct {
	PID  string
	Arch string
	// Started is false when a healthy agent was already running.
	Started bool
}

// Install makes sure the agent is installed, current and running. It is safe
// to call on a device that already has a healthy agent, which it leaves alone
// unless force is set.
func (i *Installer) Install(ctx context.Context, target Target, force bool) (Result, error) {
	if !i.Available() {
		return Result{}, errors.New("the master has no agent builds to install (run 'make build')")
	}
	if err := target.Validate(); err != nil {
		return Result{}, err
	}
	// One SSH connection serves the config read, both install attempts and the
	// upload. Opening a new connection per step cost up to four per install and
	// made an install fail on a device that could only accept one session.
	client, err := i.connect(ctx, target)
	if err != nil {
		return Result{}, err
	}
	defer client.Close()

	configJSON, err := i.readMergedConfig(client, target, map[string]any{
		"master_url": target.MasterURL,
		"join_token": target.JoinToken,
		"name":       target.Name,
		"deploy_id":  target.DeployID,
	})
	if err != nil {
		return Result{}, err
	}
	params := agentdist.InstallParams{
		Dir:        target.RemoteBase,
		MasterURL:  target.MasterURL,
		JoinToken:  target.JoinToken,
		Name:       target.Name,
		DeployID:   target.DeployID,
		Force:      force,
		ConfigJSON: configJSON,
	}
	script := i.Dist.InstallScript(params)

	output, err := i.runCommandOn(client, "sh -s", strings.NewReader(script))
	if arch := field(output, "GLOSKI_NEED_UPLOAD", "arch"); err != nil && arch != "" {
		// The device lacks the current build. Copy it over and run again.
		build := i.Dist.Build(arch)
		if build == nil {
			return Result{}, fmt.Errorf("the master has no agent build for linux/%s", arch)
		}
		if err := i.uploadOn(client, target, build.Data); err != nil {
			return Result{}, err
		}
		output, err = i.runCommandOn(client, "sh -s", strings.NewReader(script))
	}
	if err != nil {
		return Result{}, err
	}
	result := Result{
		PID:     field(output, "GLOSKI_INSTALLED", "pid"),
		Arch:    field(output, "GLOSKI_INSTALLED", "arch"),
		Started: field(output, "GLOSKI_INSTALLED", "started") == "yes",
	}
	if result.PID == "" {
		return Result{}, fmt.Errorf("unexpected installer output %q", output)
	}
	return result, nil
}

// readMergedConfig overlays the fields the master owns on the config already
// on the device. A failed read or an unreadable file is an error: guessing that
// there was no config would overwrite the operator's settings with defaults.
func (i *Installer) readMergedConfig(client *ssh.Client, target Target, supplied map[string]any) (string, error) {
	configPath := path.Join(target.RemoteBase, "agent.json")
	// A missing file is fine; a cat that fails on an existing file is not.
	command := fmt.Sprintf("if [ -f %s ]; then cat %s; fi", quote(configPath), quote(configPath))
	output, err := i.runCommandOn(client, command, nil)
	if err != nil {
		return "", fmt.Errorf("cannot read the existing agent config on %s: %w", target.Host, err)
	}
	existing := map[string]any{}
	if text := strings.TrimSpace(output); text != "" {
		if err := json.Unmarshal([]byte(text), &existing); err != nil {
			return "", fmt.Errorf("the existing agent config on %s cannot be parsed: %w", target.Host, err)
		}
	}
	agent, _ := existing["agent"].(map[string]any)
	if agent == nil {
		agent = map[string]any{}
	}
	for key, value := range supplied {
		agent[key] = value
	}
	if len(existing) == 0 {
		existing = map[string]any{"agent": agent}
	} else {
		existing["agent"] = agent
	}
	merged, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return "", fmt.Errorf("cannot merge the agent config: %w", err)
	}
	return string(merged), nil
}

// ConnectEvidence is the structured information collected when an installed
// agent never connected. The raw log tail is kept only as detail.
type ConnectEvidence struct {
	MasterURL string `json:"master_url"`
	// AgentAlive is nil when the process state could not be read; a false
	// value must mean the pid file exists and the process is gone.
	AgentAlive   *bool  `json:"agent_alive,omitempty"`
	DialError    string `json:"dial_error"`
	LogTail      string `json:"log_tail"`
	CollectError string `json:"collect_error,omitempty"`
}

// CollectConnectEvidence reads the device side of a failed connection. It never
// changes anything on the device. A failed SSH connection is reported inside the
// struct instead of as an error, so the caller can keep a previously collected
// bundle when the collection itself fails.
func (i *Installer) CollectConnectEvidence(ctx context.Context, target Target) ConnectEvidence {
	// Normalize first: a Target built by the lifecycle has no RemoteBase yet,
	// and reading "" would look for the agent's files at the filesystem root.
	if err := target.Validate(); err != nil {
		return ConnectEvidence{CollectError: err.Error()}
	}
	client, err := i.connect(ctx, target)
	if err != nil {
		return ConnectEvidence{CollectError: err.Error()}
	}
	defer client.Close()

	configPath := path.Join(target.RemoteBase, "agent.json")
	configOutput, _ := i.runCommandOn(client, fmt.Sprintf("if [ -f %s ]; then cat %s; fi", quote(configPath), quote(configPath)), nil)
	masterURL := ""
	if text := strings.TrimSpace(configOutput); text != "" {
		var cfg map[string]any
		if json.Unmarshal([]byte(text), &cfg) == nil {
			if agent, ok := cfg["agent"].(map[string]any); ok {
				if value, ok := agent["master_url"].(string); ok {
					masterURL = value
				}
			}
		}
	}

	pidCommand := fmt.Sprintf("if [ -f %s/agent.pid ]; then pid=$(cat %s/agent.pid 2>/dev/null); if [ -n \"$pid\" ] && kill -0 \"$pid\" 2>/dev/null; then echo alive; else echo dead; fi; else echo nopid; fi", target.RemoteBase, target.RemoteBase)
	pidOutput, pidErr := i.runCommandOn(client, pidCommand, nil)
	var agentAlive *bool
	if pidErr == nil && strings.TrimSpace(pidOutput) != "" {
		alive := strings.TrimSpace(pidOutput) == "alive"
		agentAlive = &alive
	}

	logPath := path.Join(target.RemoteBase, "agent.log")
	logOutput, _ := i.runCommandOn(client, fmt.Sprintf("if [ -f %s ]; then tail -n 20 %s; fi", quote(logPath), quote(logPath)), nil)
	logTail := strings.TrimSpace(logOutput)

	dialError := ""
	for _, line := range strings.Split(logTail, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "failed to connect to master") ||
			strings.Contains(line, "master refused this agent") ||
			strings.Contains(line, "Agent stream closed") {
			dialError = line
		}
	}

	// Keep the tail bounded before marshalling: cutting the JSON afterwards
	// would make the dashboard drop the whole bundle.
	if len(logTail) > 3000 {
		logTail = logTail[len(logTail)-3000:]
	}
	evidence := ConnectEvidence{
		MasterURL:  masterURL,
		AgentAlive: agentAlive,
		DialError:  dialError,
		LogTail:    logTail,
	}
	if masterURL == "" && logTail == "" {
		// The install just wrote both files. Missing both means the base
		// directory is wrong or unreadable, not that the agent said nothing.
		evidence.CollectError = fmt.Sprintf("could not read agent.json or agent.log in %s", target.RemoteBase)
	}
	return evidence
}

// Stop stops the remote agent but leaves it installed. The boolean reports
// whether a process was actually stopped.
func (i *Installer) Stop(ctx context.Context, target Target) (bool, error) {
	return i.uninstall(ctx, target, true, "GLOSKI_STOPPED")
}

// Remove stops the remote agent and deletes everything it installed.
func (i *Installer) Remove(ctx context.Context, target Target) (bool, error) {
	return i.uninstall(ctx, target, false, "GLOSKI_UNINSTALLED")
}

func (i *Installer) uninstall(ctx context.Context, target Target, stopOnly bool, marker string) (bool, error) {
	if err := target.Validate(); err != nil {
		return false, err
	}
	output, err := i.runScript(ctx, target, agentdist.UninstallScript(target.RemoteBase, stopOnly))
	if err != nil {
		return false, err
	}
	switch field(output, marker, "state") {
	case "stopped":
		return true, nil
	case "not-running":
		return false, nil
	default:
		return false, fmt.Errorf("unexpected uninstaller output %q", output)
	}
}

func (i *Installer) uploadOn(client *ssh.Client, target Target, binary []byte) error {
	destination := path.Join(target.RemoteBase, "gloski-agent.upload")
	command := fmt.Sprintf("mkdir -p %s && { cat > %s || { rm -f %s; exit 1; }; }", quote(target.RemoteBase), quote(destination), quote(destination))
	if _, err := i.runCommandOn(client, command, bytes.NewReader(binary)); err != nil {
		return fmt.Errorf("failed to copy agent binary: %w", err)
	}
	return nil
}

func (i *Installer) runScript(ctx context.Context, target Target, script string) (string, error) {
	return i.runCommand(ctx, target, "sh -s", strings.NewReader(script))
}

func (i *Installer) runCommand(ctx context.Context, target Target, command string, stdin io.Reader) (string, error) {
	client, err := i.connect(ctx, target)
	if err != nil {
		return "", err
	}
	defer client.Close()
	return i.runCommandOn(client, command, stdin)
}

// runCommandOn runs one step on an already-open SSH connection.
func (i *Installer) runCommandOn(client *ssh.Client, command string, stdin io.Reader) (string, error) {
	session, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("failed to open ssh session: %w", err)
	}
	defer session.Close()

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr
	session.Stdin = stdin

	if err := session.Run(command); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		if len(message) > 4096 {
			message = message[:4096] + "…"
		}
		if message != "" {
			return stdout.String(), fmt.Errorf("%w: %s", err, message)
		}
		return stdout.String(), err
	}
	return strings.TrimSpace(stdout.String()), nil
}
