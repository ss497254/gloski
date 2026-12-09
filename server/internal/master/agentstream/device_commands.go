package agentstream

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/proto/agentv1"
)

// File performs a file operation on an agent and waits for its result.
func (svc *Service) File(ctx context.Context, deviceID string, request *agentv1.FileRequest) (*agentv1.FileResult, error) {
	timeout := fileRequestTimeout
	// Copy, move and a recursive delete all walk a whole tree, which can take
	// far longer than the 20 s a listing or rename gets.
	if op := request.GetOp(); op == agentv1.FileOp_FILE_OP_COPY || op == agentv1.FileOp_FILE_OP_MOVE || op == agentv1.FileOp_FILE_OP_DELETE {
		timeout = fileCopyTimeout
	}
	reply, err := svc.request(ctx, deviceID, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_FileRequest{FileRequest: request},
	}, timeout)
	if err != nil {
		return nil, err
	}
	return reply.GetFileResult(), nil
}

// Processes asks an agent for its current process table.
func (svc *Service) Processes(ctx context.Context, deviceID string, limit int, sortBy string) ([]byte, error) {
	reply, err := svc.request(ctx, deviceID, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_ProcessRequest{
			ProcessRequest: &agentv1.ProcessRequest{Limit: int32(limit), Sort: sortBy},
		},
	}, processRequestTimeout)
	if err != nil {
		return nil, err
	}
	result := reply.GetProcessResult()
	if result == nil {
		return nil, errors.New("agent returned no process result")
	}
	return []byte(result.GetJson()), nil
}

// HostTool inspects or controls a systemd unit or container on an agent and
// waits for its result. Names are validated again on the device.
func (svc *Service) HostTool(ctx context.Context, deviceID, kind, op, name string) (json.RawMessage, error) {
	reply, err := svc.request(ctx, deviceID, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_HostTool{
			HostTool: &agentv1.HostToolRequest{Kind: kind, Op: op, Name: name},
		},
	}, hostToolRequestTimeout)
	if err != nil {
		return nil, err
	}
	result := reply.GetHostToolResult()
	if result == nil {
		return nil, errors.New("agent returned no host tool result")
	}
	if result.GetError() != "" {
		return nil, &RemoteError{Message: result.GetError()}
	}
	return json.RawMessage(result.GetJson()), nil
}

// Check asks an agent to run one native probe and waits for its result.
func (svc *Service) Check(ctx context.Context, deviceID string, definition checks.Definition) (checks.Result, error) {
	accepted := make([]int32, 0, len(definition.Accepted))
	for _, code := range definition.Accepted {
		accepted = append(accepted, int32(code))
	}
	reply, err := svc.request(ctx, deviceID, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_CheckRequest{
			CheckRequest: &agentv1.CheckRequest{
				CheckId:    definition.ID(),
				Kind:       string(definition.Kind),
				Target:     definition.Target,
				Accepted:   accepted,
				TimeoutMs:  int32(definition.Timeout.Milliseconds()),
				SkipVerify: definition.SkipVerify,
			},
		},
	}, checkRequestTimeout)
	if err != nil {
		return checks.Result{}, err
	}
	payload := reply.GetCheckResult()
	if payload == nil {
		return checks.Result{}, errors.New("agent returned no check result")
	}
	details := make([]checks.Detail, 0, len(payload.GetDetails()))
	for _, detail := range payload.GetDetails() {
		details = append(details, checks.Detail{Key: detail.GetKey(), Value: detail.GetValue()})
	}
	return checks.Result{
		CheckID:    definition.ID(),
		DeviceID:   deviceID,
		Status:     checks.Status(payload.GetStatus()),
		Summary:    payload.GetSummary(),
		Details:    details,
		RanAt:      time.Now().UTC(),
		DurationMS: payload.GetDurationMs(),
		Interval:   definition.Interval,
	}, nil
}

// ShutdownMode says what an agent should do after it stops.
type ShutdownMode int

const (
	// ShutdownExit ends the agent process.
	ShutdownExit ShutdownMode = iota
	// ShutdownUninstall removes the agent from the device.
	ShutdownUninstall
)

// Shutdown asks an agent to stop itself.
func (svc *Service) Shutdown(ctx context.Context, deviceID string, mode ShutdownMode) error {
	conn, err := svc.connection(deviceID)
	if err != nil {
		return err
	}
	return conn.command(ctx, &agentv1.MasterMessage{
		Payload: &agentv1.MasterMessage_Shutdown{Shutdown: &agentv1.Shutdown{Uninstall: mode == ShutdownUninstall}},
	})
}

// Connected reports whether an agent stream is live.
func (svc *Service) Connected(deviceID string) bool {
	_, err := svc.connection(deviceID)
	return err == nil
}
