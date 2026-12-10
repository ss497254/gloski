// Package scripts persists master-owned shell scripts, managed services,
// target assignments, and schedules.
package scripts

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// ParamEnvPrefix prefixes script parameters passed to the shell environment.
const ParamEnvPrefix = "GLOSKI_PARAM_"

var paramNamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// ScriptParam describes an optional runtime parameter exposed as GLOSKI_PARAM_<NAME>.
type ScriptParam struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Default  string `json:"default,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// ResolveParamEnv validates supplied parameter values against defined params
// and returns GLOSKI_PARAM_<NAME> environment variables ready for RunJob.
func ResolveParamEnv(params []ScriptParam, supplied map[string]string) (map[string]string, error) {
	if len(params) == 0 {
		return nil, nil
	}
	env := make(map[string]string, len(params))
	for _, p := range params {
		val := p.Default
		if supplied != nil {
			if raw, ok := supplied[p.Name]; ok {
				val = raw
			}
		}
		if p.Required && strings.TrimSpace(val) == "" {
			return nil, fmt.Errorf("%w: missing required parameter %q", ErrInvalidScript, p.Name)
		}
		if val != "" {
			env[ParamEnvPrefix+p.Name] = val
		}
	}
	if len(env) == 0 {
		return nil, nil
	}
	return env, nil
}

// Script kinds.
const (
	KindTask    = "task"
	KindService = "service"
)

// Restart policies for managed services.
const (
	RestartNever     = "never"
	RestartOnFailure = "on-failure"
	RestartAlways    = "always"
)

// Target desired states.
const (
	DesiredRunning = "running"
	DesiredStopped = "stopped"
)

// Target runtime statuses.
const (
	TargetIdle       = "idle"
	TargetRunning    = "running"
	TargetRestarting = "restarting"
	TargetStopped    = "stopped"
	TargetBackoff    = "backoff"
	TargetCrashLoop  = "crash_loop"
	TargetSkipped    = "skipped"
)

// Sentinel errors returned by the scripts store.
var (
	ErrScriptNotFound = errors.New("script not found")
	ErrTargetNotFound = errors.New("script target not found")
	ErrInvalidScript  = errors.New("invalid script")
)

// Script is a master-owned shell script that runs as a task, schedule, or
// managed service on one or more devices.
type Script struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Kind             string        `json:"kind"`
	Command          string        `json:"command"`
	CWD              string        `json:"cwd,omitempty"`
	StopCommand      string        `json:"stop_command,omitempty"`
	Schedule         string        `json:"schedule,omitempty"`
	Enabled          bool          `json:"enabled"`
	RestartPolicy    string        `json:"restart_policy"`
	TimeoutSec       int           `json:"timeout_sec"`
	ConfirmBeforeRun bool          `json:"confirm_before_run"`
	Exclusive        bool          `json:"exclusive"`
	Params           []ScriptParam `json:"params"`
	// Healthcheck is a separate shell script run on the device while a
	// service runs: exit 0 = healthy. Empty command means no healthcheck.
	// Interval/failure zeros mean the defaults in EffectiveHealthcheck*.
	HealthcheckCommand     string     `json:"healthcheck_command,omitempty"`
	HealthcheckIntervalSec int        `json:"healthcheck_interval_sec"`
	HealthcheckFailures    int        `json:"healthcheck_failures"`
	LastScheduledAt        *time.Time `json:"last_scheduled_at,omitempty"`
	CreatedAt              time.Time  `json:"created_at"`
	UpdatedAt              time.Time  `json:"updated_at"`
	Targets                []Target   `json:"targets"`
}

// Target tracks one device's independent state for a Script.
type Target struct {
	ScriptID            string     `json:"script_id"`
	DeviceID            string     `json:"device_id"`
	DesiredState        string     `json:"desired_state"`
	Status              string     `json:"status"`
	CurrentJobID        string     `json:"current_job_id,omitempty"`
	LastJobID           string     `json:"last_job_id,omitempty"`
	CommandOverride     string     `json:"command_override,omitempty"`
	CWDOverride         string     `json:"cwd_override,omitempty"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	NextRestartAt       *time.Time `json:"next_restart_at,omitempty"`
	LastRunAt           *time.Time `json:"last_run_at,omitempty"`
	LastStatus          string     `json:"last_status,omitempty"`
	LastError           string     `json:"last_error,omitempty"`
	LastHealthAt        *time.Time `json:"last_health_at,omitempty"`
	HealthFailures      int        `json:"health_failures"`
	HealthError         string     `json:"health_error,omitempty"`
}

// EffectiveCommand resolves the command and working directory for a target,
// applying any per-device override on top of the base script.
func EffectiveCommand(script Script, target *Target) (command, cwd string) {
	command = script.Command
	cwd = script.CWD
	if target != nil {
		if target.CommandOverride != "" {
			command = target.CommandOverride
		}
		if target.CWDOverride != "" {
			cwd = target.CWDOverride
		}
	}
	return command, cwd
}

// ClearTime is the TargetPatch value that resets a nullable time to NULL.
// The field is **time.Time so "clear it" (a pointer to a nil time) differs
// from "leave it unchanged" (a nil field).
func ClearTime() **time.Time {
	var cleared *time.Time
	return &cleared
}

// TimePtr wraps an optional time for a **time.Time patch field.
func TimePtr(t *time.Time) **time.Time {
	return &t
}

// StrPtr points at a copy of s for a *string patch field, so call sites read
// `LastError: scripts.StrPtr("")` instead of declaring an empty variable.
func StrPtr(s string) *string {
	return &s
}

// TargetPatch updates runtime fields on a script target.
type TargetPatch struct {
	Status              string
	CurrentJobID        *string
	LastJobID           *string
	ConsecutiveFailures *int
	NextRestartAt       **time.Time
	LastRunAt           *time.Time
	LastStatus          *string
	LastError           *string
	LastHealthAt        *time.Time
	HealthFailures      *int
	HealthError         *string
}

// Healthcheck defaults when the stored zeros mean "unset".
const (
	DefaultHealthcheckIntervalSec = 60
	DefaultHealthcheckFailures    = 3
	MinHealthcheckIntervalSec     = 10
	// HealthcheckTimeout must stay below the master's 10s check-request
	// deadline (agentstream), or agent-side timeouts surface as transport
	// errors instead of counted health failures.
	HealthcheckTimeout = 9 * time.Second
)

// EffectiveHealthcheckInterval returns how often to run the healthcheck.
func EffectiveHealthcheckInterval(script Script) time.Duration {
	if script.HealthcheckIntervalSec <= 0 {
		return DefaultHealthcheckIntervalSec * time.Second
	}
	return time.Duration(script.HealthcheckIntervalSec) * time.Second
}

// EffectiveHealthcheckThreshold returns the consecutive failures that
// trigger a restart (for policies that restart on health failure).
func EffectiveHealthcheckThreshold(script Script) int {
	if script.HealthcheckFailures <= 0 {
		return DefaultHealthcheckFailures
	}
	return script.HealthcheckFailures
}

// ServiceTarget pairs a service Script with one assigned Target.
type ServiceTarget struct {
	Script Script
	Target Target
}

// RunResult reports the outcome of running a script on one device.
type RunResult struct {
	DeviceID string `json:"device_id"`
	JobID    string `json:"job_id,omitempty"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
}
