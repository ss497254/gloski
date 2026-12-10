package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ss497254/gloski/proto/agentv1"
)

// Host tools use the host's own CLI, never a shell, so an argument can never
// turn into another command. Names are validated with strict allowlists.
const hostToolTimeout = 20 * time.Second

var (
	unitNamePattern  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9:_.@\\-]{0,250}\.(service|socket|timer|target|mount|automount|path)$`)
	containerPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

var hostToolOps = map[string]bool{
	"list": true, "start": true, "stop": true, "restart": true, "logs": true,
}

const (
	hostToolLogLines = 500
	hostToolLogBytes = 64 << 10
)

// logsJSON caps raw log output to the last hostToolLogBytes and returns it
// as lines, so a chatty unit cannot flood the agent stream.
func logsJSON(name string, output []byte) (string, error) {
	if len(output) > hostToolLogBytes {
		output = output[len(output)-hostToolLogBytes:]
		if idx := bytes.IndexByte(output, '\n'); idx >= 0 {
			output = output[idx+1:]
		}
	}
	text := strings.TrimRight(string(output), "\n")
	var lines []string
	if text != "" {
		lines = strings.Split(text, "\n")
		if len(lines) > hostToolLogLines {
			lines = lines[len(lines)-hostToolLogLines:]
		}
	}
	if lines == nil {
		lines = []string{}
	}
	raw, err := json.Marshal(map[string]any{"name": name, "op": "logs", "lines": lines})
	return string(raw), err
}

type unitRow struct {
	Unit        string `json:"unit"`
	Load        string `json:"load"`
	Active      string `json:"active"`
	Sub         string `json:"sub"`
	Description string `json:"description"`
}

func (rt *Runtime) handleHostTool(ctx context.Context, id string, request *agentv1.HostToolRequest) {
	result := &agentv1.HostToolResult{}
	if request != nil {
		raw, err := rt.runHostTool(request.GetKind(), request.GetOp(), request.GetName())
		if err != nil {
			result.Error = err.Error()
		} else {
			result.Json = raw
		}
	} else {
		result.Error = "empty host tool request"
	}
	logCommandFailure(ctx, "host_tool", id, result.GetError())
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload:   &agentv1.AgentMessage_HostToolResult{HostToolResult: result},
	})
}

func (rt *Runtime) runHostTool(kind, op, name string) (string, error) {
	if !hostToolOps[op] {
		return "", errors.New("unsupported operation: " + op)
	}
	switch kind {
	case "user-service":
		// Only the agent user's own units, via systemctl --user. System
		// units are deliberately not managed: there are too many to scan.
		return rt.runServiceTool(op, name)
	case "container":
		return rt.runContainerTool(op, name)
	default:
		return "", errors.New("unsupported host tool kind: " + kind)
	}
}

func (rt *Runtime) runServiceTool(op, name string) (string, error) {
	if op == "list" {
		if name != "" {
			return "", errors.New("name must be empty for list")
		}
		return rt.listServices()
	}
	if !unitNamePattern.MatchString(name) {
		return "", errors.New("invalid systemd unit name")
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostToolTimeout)
	defer cancel()
	if op == "logs" {
		// systemctl has no logs verb; journalctl reads the user journal.
		output, err := exec.CommandContext(ctx, "journalctl", "--user", "-u", name, "--no-pager", "-o", "short-iso", "-n", fmt.Sprint(hostToolLogLines)).CombinedOutput()
		if err != nil {
			return "", hostToolError(ctx, err, output)
		}
		return logsJSON(name, output)
	}
	output, err := exec.CommandContext(ctx, "systemctl", append(userUnitArgs(), op, name)...).CombinedOutput()
	if err != nil {
		return "", hostToolError(ctx, err, output)
	}
	raw, err := json.Marshal(map[string]string{"unit": name, "op": op})
	return string(raw), err
}

// userUnitArgs selects the agent user's own units for every systemctl call.
func userUnitArgs() []string {
	return []string{"--user"}
}

func (rt *Runtime) listServices() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hostToolTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, "systemctl", append(userUnitArgs(), "list-units", "--type=service", "--all", "--no-pager", "--output=json")...).Output()
	if err == nil {
		var rows []unitRow
		if err := json.Unmarshal(output, &rows); err == nil {
			sortServiceRows(rows)
			raw, err := json.Marshal(rows)
			return string(raw), err
		}
	}
	// Older systemd has no --output=json. Fall back to a plain listing.
	ctx2, cancel2 := context.WithTimeout(context.Background(), hostToolTimeout)
	defer cancel2()
	plain, fallbackErr := exec.CommandContext(ctx2, "systemctl", append(userUnitArgs(), "list-units", "--type=service", "--all", "--no-pager", "--no-legend")...).Output()
	if fallbackErr != nil {
		return "", hostToolError(ctx2, fallbackErr, plain)
	}
	var rows []unitRow
	for _, line := range strings.Split(string(plain), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		description := ""
		if len(fields) > 4 {
			description = strings.Join(fields[4:], " ")
		}
		rows = append(rows, unitRow{
			Unit: fields[0], Load: fields[1], Active: fields[2], Sub: fields[3], Description: description,
		})
	}
	sortServiceRows(rows)
	raw, err := json.Marshal(rows)
	return string(raw), err
}

func sortServiceRows(rows []unitRow) {
	rank := map[string]int{"failed": 0, "inactive": 1, "activating": 2, "active": 3}
	sort.SliceStable(rows, func(i, j int) bool {
		ri, ok := rank[rows[i].Active]
		if !ok {
			ri = 4
		}
		rj, ok := rank[rows[j].Active]
		if !ok {
			rj = 4
		}
		if ri != rj {
			return ri < rj
		}
		return rows[i].Unit < rows[j].Unit
	})
}

// containerRuntime uses Podman only. It is rootless on the owner's devices,
// and keeping one runtime makes container actions predictable.
func containerRuntime() (string, error) {
	path, err := exec.LookPath("podman")
	if err != nil {
		return "", errors.New("podman is not installed on this device")
	}
	return path, nil
}

func (rt *Runtime) runContainerTool(op, name string) (string, error) {
	// Check the request before looking for Podman, so a bad name is reported
	// as a bad name on every device, with or without Podman.
	if op == "list" && name != "" {
		return "", errors.New("name must be empty for list")
	}
	if op != "list" && !containerPattern.MatchString(name) {
		return "", errors.New("invalid container name or ID")
	}
	runtime, err := containerRuntime()
	if err != nil {
		return "", err
	}
	if op == "list" {
		ctx, cancel := context.WithTimeout(context.Background(), hostToolTimeout)
		defer cancel()
		output, err := exec.CommandContext(ctx, runtime, "ps", "-a", "--format", "json").Output()
		if err != nil {
			return "", hostToolError(ctx, err, output)
		}
		rows := parseContainers(output)
		sort.SliceStable(rows, func(i, j int) bool {
			si, _ := rows[i]["State"].(string)
			sj, _ := rows[j]["State"].(string)
			if si != sj {
				return si < sj
			}
			return containerLabel(rows[i]) < containerLabel(rows[j])
		})
		raw, err := json.Marshal(rows)
		return string(raw), err
	}
	ctx, cancel := context.WithTimeout(context.Background(), hostToolTimeout)
	defer cancel()
	if op == "logs" {
		// Never the bare verb: podman logs without --tail is unbounded.
		output, err := exec.CommandContext(ctx, runtime, "logs", "--tail", fmt.Sprint(hostToolLogLines), name).CombinedOutput()
		if err != nil {
			return "", hostToolError(ctx, err, output)
		}
		return logsJSON(name, output)
	}
	output, err := exec.CommandContext(ctx, runtime, op, name).CombinedOutput()
	if err != nil {
		return "", hostToolError(ctx, err, output)
	}
	raw, err := json.Marshal(map[string]string{"name": name, "op": op, "runtime": filepath.Base(runtime)})
	return string(raw), err
}

// parseContainers accepts Podman's JSON array and, defensively, line-delimited
// objects from older runtimes.
func parseContainers(output []byte) []map[string]any {
	var rows []map[string]any
	if err := json.Unmarshal(output, &rows); err == nil {
		return rows
	}
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row map[string]any
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			continue
		}
		rows = append(rows, row)
	}
	return rows
}

// containerLabel returns a display name from the runtime's JSON shape: Podman
// uses an array of names; a plain string is tolerated for compatibility.
func containerLabel(row map[string]any) string {
	if names, ok := row["Names"].([]any); ok {
		for _, name := range names {
			if text, ok := name.(string); ok && text != "" {
				return text
			}
		}
	}
	if text, ok := row["Names"].(string); ok {
		return text
	}
	if text, ok := row["Id"].(string); ok {
		return text
	}
	if text, ok := row["ID"].(string); ok {
		return text
	}
	return ""
}

// hostToolError reports a timed-out CLI call as a timeout. Killing the local
// command does not undo a systemd or podman operation that already reached the
// daemon, so "signal: killed" would be an actively misleading reason.
func hostToolError(ctx context.Context, err error, output []byte) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("timed out after %s; the operation may still have completed", hostToolTimeout)
	}
	return commandError(err, output)
}

// commandError returns one short line describing a failed CLI call, including
// stderr when the process provided it.
func commandError(err error, output []byte) error {
	detail := strings.TrimSpace(string(output))
	if detail == "" {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			detail = strings.TrimSpace(string(exitErr.Stderr))
		}
	}
	if detail == "" {
		return errors.New(err.Error())
	}
	if len(detail) > 500 {
		detail = detail[:500]
	}
	if idx := strings.IndexByte(detail, '\n'); idx >= 0 {
		detail = detail[:idx]
	}
	return fmt.Errorf("%s: %s", err.Error(), detail)
}
