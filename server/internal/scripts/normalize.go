package scripts

import (
	"fmt"
	"math"
	"strings"
)

// SaveInput normalization shared by Create and Update: trimming,
// defaults and validation, so a stored script is always well-formed.

func normalizeParams(params []ScriptParam, scheduled bool) ([]ScriptParam, error) {
	if len(params) == 0 {
		return []ScriptParam{}, nil
	}
	// Param names are also the keys the dashboard sends back on a run, so
	// reject duplicates here rather than letting one silently shadow another.
	seen := make(map[string]bool, len(params))
	normalized := make([]ScriptParam, 0, len(params))
	for _, param := range params {
		name := strings.TrimSpace(param.Name)
		if !paramNamePattern.MatchString(name) {
			return nil, fmt.Errorf("%w: invalid parameter name %q (use uppercase letters, digits, underscores)", ErrInvalidScript, param.Name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate parameter name %q", ErrInvalidScript, name)
		}
		seen[name] = true
		if scheduled && param.Required && strings.TrimSpace(param.Default) == "" {
			return nil, fmt.Errorf("%w: scheduled script parameter %q must have a default value", ErrInvalidScript, name)
		}
		normalized = append(normalized, ScriptParam{
			Name:     name,
			Label:    strings.TrimSpace(param.Label),
			Default:  param.Default,
			Required: param.Required,
		})
	}
	return normalized, nil
}

func normalizeInput(in SaveInput) (SaveInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Command = strings.TrimSpace(in.Command)
	in.CWD = strings.TrimSpace(in.CWD)
	in.StopCommand = strings.TrimSpace(in.StopCommand)
	in.Schedule = strings.TrimSpace(in.Schedule)
	in.HealthcheckCommand = strings.TrimSpace(in.HealthcheckCommand)
	if in.Name == "" {
		return in, fmt.Errorf("%w: name is required", ErrInvalidScript)
	}
	if in.Command == "" {
		return in, fmt.Errorf("%w: command is required", ErrInvalidScript)
	}
	if in.Kind == "" {
		in.Kind = KindTask
	}
	if in.Kind != KindTask && in.Kind != KindService {
		return in, fmt.Errorf("%w: invalid kind %q", ErrInvalidScript, in.Kind)
	}
	if in.Kind == KindService {
		in.Schedule = ""
		in.TimeoutSec = 0
		in.ConfirmBeforeRun = false
		in.Exclusive = false
		in.Params = nil
	} else {
		in.HealthcheckCommand = ""
		in.HealthcheckIntervalSec = 0
		in.HealthcheckFailures = 0
	}
	if in.HealthcheckCommand == "" {
		in.HealthcheckIntervalSec = 0
		in.HealthcheckFailures = 0
	}
	if in.HealthcheckIntervalSec < 0 || in.HealthcheckIntervalSec > math.MaxInt32 || (in.HealthcheckIntervalSec > 0 && in.HealthcheckIntervalSec < MinHealthcheckIntervalSec) {
		return in, fmt.Errorf("%w: healthcheck_interval_sec must be 0 or between %d and %d", ErrInvalidScript, MinHealthcheckIntervalSec, math.MaxInt32)
	}
	if in.HealthcheckFailures < 0 {
		return in, fmt.Errorf("%w: healthcheck_failures must not be negative", ErrInvalidScript)
	}
	if in.TimeoutSec < 0 || in.TimeoutSec > math.MaxInt32 {
		return in, fmt.Errorf("%w: timeout_sec must be between 0 and %d", ErrInvalidScript, math.MaxInt32)
	}
	if err := ValidateSchedule(in.Schedule); err != nil {
		return in, fmt.Errorf("%w: %v", ErrInvalidScript, err)
	}
	normParams, err := normalizeParams(in.Params, in.Kind == KindTask && in.Schedule != "")
	if err != nil {
		return in, err
	}
	in.Params = normParams
	if in.RestartPolicy == "" {
		if in.Kind == KindService {
			in.RestartPolicy = RestartOnFailure
		} else {
			in.RestartPolicy = RestartNever
		}
	}
	switch in.RestartPolicy {
	case RestartNever, RestartOnFailure, RestartAlways:
	default:
		return in, fmt.Errorf("%w: invalid restart policy %q", ErrInvalidScript, in.RestartPolicy)
	}
	in.DeviceIDs = uniqueNonEmpty(in.DeviceIDs)
	return in, nil
}

func uniqueNonEmpty(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}
