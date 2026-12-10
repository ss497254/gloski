// Package errcode is the one list of stable error codes. A code is a short
// snake_case string that names what went wrong in a way a person can search
// for: it appears as the `code` attribute on log lines and spans, in the
// `code` field of an API error body, and as the code of a /health check.
//
// Codes cover the agent-facing operations and deploy/lifecycle. Add one only
// where it helps someone find or act on a failure; do not catalogue every
// error. docs/http-api.md lists them, so update it when this list changes.
package errcode

import (
	"errors"
	"strings"
)

const (
	// AgentOffline: the device has no live agent stream, so the command could
	// not be sent.
	AgentOffline = "agent_offline"
	// AgentTimeout: the agent is connected but did not answer in time.
	AgentTimeout = "agent_timeout"
	// AgentError: the agent ran the command and reported a failure that no
	// more specific code describes.
	AgentError = "agent_error"
	// AgentRejected: the master refused an agent's connection (wrong protocol
	// version, unknown token, duplicate machine).
	AgentRejected = "agent_rejected"
	// AgentNotConnected: an install finished but the agent never connected.
	AgentNotConnected = "agent_not_connected"

	// FileNotFound: the path does not exist on the device.
	FileNotFound = "file_not_found"
	// PermissionDenied: the agent's user may not read or change the path.
	PermissionDenied = "permission_denied"
	// FileExists: a copy or move target already exists and the request did not
	// say what to do (overwrite, skip or rename). The 409 answer lists the
	// conflicting names so the dashboard can ask.
	FileExists = "file_exists"
	// CopyIntoItself: a folder would be copied or moved into itself or one of
	// its own subfolders.
	CopyIntoItself = "copy_into_itself"
	// ProtectedPath: a delete, rename, move or copy destination is a protected
	// system directory or below one (paths under /tmp are allowed).
	ProtectedPath = "protected_path"
	// PathNotAllowed: the path is outside the device's allowed roots.
	PathNotAllowed = "path_not_allowed"
	// FileTooLarge: the file is too large to open in the editor.
	FileTooLarge = "file_too_large"
	// BinaryFile: the editor refused a file that looks binary.
	BinaryFile = "binary_file"
	// TransferTimeout: a file download or upload did not finish in time.
	TransferTimeout = "transfer_timeout"
	// TransferFailed: a file download or upload failed for another reason.
	TransferFailed = "transfer_failed"
	// PeerUnreachable: in a copy between devices the target device could not
	// connect to the source device directly, so the file went through the
	// master instead. Recorded as the reason for the master path, not as a
	// failure.
	PeerUnreachable = "peer_unreachable"
	// SpecialFileSkipped: a copy left out a device, pipe or socket.
	SpecialFileSkipped = "special_file_skipped"
	// FileOpCancelled: the owner cancelled a file operation.
	FileOpCancelled = "file_op_cancelled"

	// DeployNoMasterURL: the master does not know an address remote agents can
	// dial, so it refuses to install one.
	DeployNoMasterURL = "deploy_no_master_url"
	// DeployNoBuilds: the master has no agent build to install.
	DeployNoBuilds = "deploy_no_builds"
	// DeployInvalid: the deploy request or stored SSH details are invalid.
	DeployInvalid = "deploy_invalid"
	// DeployFailed: the install script failed on the device.
	DeployFailed = "deploy_failed"
	// NotDeployed: the master has no SSH details for the device.
	NotDeployed = "not_deployed"

	// SSHUnreachable: no TCP connection to the device's SSH port.
	SSHUnreachable = "ssh_unreachable"
	// SSHAuthFailed: the device refused the SSH login (no Tailscale SSH and no
	// accepted key).
	SSHAuthFailed = "ssh_auth_failed"
	// SSHHostKeyChanged: the device presented a different SSH host key.
	SSHHostKeyChanged = "ssh_host_key_changed"
	// SSHKeyUnreadable: the configured SSH key file cannot be read or parsed.
	SSHKeyUnreadable = "ssh_key_unreadable"
	// InstallDirNotWritable: the agent install directory (/tmp/gloski) cannot
	// be written by the SSH user.
	InstallDirNotWritable = "install_dir_not_writable"

	// SettingPinned: a PATCH tried to change a setting fixed by the config
	// file or an environment variable.
	SettingPinned = "setting_pinned"
	// SettingInvalid: a PATCH value is out of range or malformed.
	SettingInvalid = "setting_invalid"

	// Health check codes. Each names the condition a failing check reports.

	// TailscaleDown: the tailscale0 interface is missing on the master.
	TailscaleDown = "tailscale_down"
	// TailscaleAPIUnreachable: tailscaled's LocalAPI does not answer.
	TailscaleAPIUnreachable = "tailscale_api_unreachable"
	// TailscaleDNSUnknown: the master's MagicDNS name is not known.
	TailscaleDNSUnknown = "tailscale_dns_unknown"
	// AgentURLMissing: no address is configured for remote agents.
	AgentURLMissing = "agent_url_missing"
	// AgentURLNotLocal: the advertised agent URL does not resolve to an
	// address the master is listening on.
	AgentURLNotLocal = "agent_url_not_local"
	// DataDirNotWritable: the master cannot write to its data directory.
	DataDirNotWritable = "data_dir_not_writable"
	// TailnetPeerOffline: Tailscale sees the device but it is offline.
	TailnetPeerOffline = "tailnet_peer_offline"
	// AgentNotRoot: the agent's SSH user is not root. Informational: some
	// files and processes will be out of reach.
	AgentNotRoot = "agent_not_root"
	// DatabaseUnhealthy: the master database failed quick_check or is on the
	// wrong schema version.
	DatabaseUnhealthy = "database_unhealthy"
	// JoinTokenMissing: the join token file is missing or unusable.
	JoinTokenMissing = "join_token_missing"
	// LowDiskSpace: the data directory's disk is nearly full.
	LowDiskSpace = "low_disk_space"
	// BackupStale: the latest backup is old or not restorable.
	BackupStale = "backup_stale"
	// MasterAgentDown: the master's own agent has no live session.
	MasterAgentDown = "master_agent_down"
	// AgentBuildsMissing: some CPU architectures have no embedded agent build.
	AgentBuildsMissing = "agent_builds_missing"
	// MaintenanceFailed: the last maintenance and backup run failed.
	MaintenanceFailed = "maintenance_failed"
	// LogStoreUnavailable: logs.db could not be opened or read.
	LogStoreUnavailable = "log_store_unavailable"

	// Dashboard issue reasons. Each names why a fleet issue was raised, so
	// the dashboard can show the reason beside the fix button.
	HighCPU = "high_cpu"
	// HighMemory: device memory use is above the issue threshold.
	HighMemory = "high_memory"
	// TaskFailed: a job finished with an error.
	TaskFailed = "task_failed"
	// TaskAbandoned: a job was lost when its agent disappeared.
	TaskAbandoned = "task_abandoned"
	// AgentStopped: the agent is stopped on purpose (deploy status stopped).
	AgentStopped = "agent_stopped"
	// AgentInstallPending: an install was recorded but has not finished.
	AgentInstallPending = "agent_install_pending"
	// CheckResultsUnavailable: saved check results could not be read.
	CheckResultsUnavailable = "check_results_unavailable"
)

// Error carries a code beside an error without changing its text, so callers
// that match on the message or use errors.Is keep working.
type Error struct {
	Code string
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

// Wrap attaches code to err. A nil err stays nil, and an err that already
// carries a code keeps it.
func Wrap(code string, err error) error {
	if err == nil || code == "" {
		return err
	}
	if Of(err) != "" {
		return err
	}
	return &Error{Code: code, Err: err}
}

// New returns an error with a code and a plain message.
func New(code, message string) error {
	return &Error{Code: code, Err: errors.New(message)}
}

// Of returns the code carried by err, or "".
func Of(err error) string {
	var coded *Error
	if errors.As(err, &coded) {
		return coded.Code
	}
	return ""
}

// FromMessage classifies an error reported by an agent as text. Agents send
// only a message, so the common file failures are recognised by the words the
// operating system uses.
func FromMessage(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "no such file or directory"), strings.Contains(lower, "file does not exist"):
		return FileNotFound
	case strings.Contains(lower, "permission denied"), strings.Contains(lower, "operation not permitted"):
		return PermissionDenied
	case strings.Contains(lower, "destination path already exists"):
		return FileExists
	case strings.Contains(lower, "into itself"):
		return CopyIntoItself
	case strings.Contains(lower, "dangerous path operation"), strings.Contains(lower, "protected system directory"):
		return ProtectedPath
	case strings.Contains(lower, "path not allowed"):
		return PathNotAllowed
	case strings.Contains(lower, "file too large"):
		return FileTooLarge
	case strings.Contains(lower, "binary file not supported"):
		return BinaryFile
	default:
		return ""
	}
}
