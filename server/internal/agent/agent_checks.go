package agent

import (
	"context"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/proto/agentv1"
)

// handleCheck runs one native probe on the device and sends its typed result
// back on the same stream. The master decides what to store.
func (rt *Runtime) handleCheck(id string, request *agentv1.CheckRequest) {
	if request == nil {
		return
	}
	// Bound concurrent probes (shell probes fork processes): excess checks
	// queue here on their own goroutines instead of spawning unboundedly.
	rt.checkOnce.Do(func() { rt.checkSem = make(chan struct{}, 4) })
	rt.checkSem <- struct{}{}
	defer func() { <-rt.checkSem }()
	definition := checks.Definition{
		Kind:       checks.ProbeKind(request.GetKind()),
		Target:     request.GetTarget(),
		Accepted:   acceptedStatuses(request.GetAccepted()),
		Timeout:    time.Duration(request.GetTimeoutMs()) * time.Millisecond,
		SkipVerify: request.GetSkipVerify(),
	}
	result := definition.Run(context.Background(), rt.deviceID)
	details := make([]*agentv1.CheckDetail, 0, len(result.Details))
	for _, detail := range result.Details {
		details = append(details, &agentv1.CheckDetail{Key: detail.Key, Value: detail.Value})
	}
	_ = rt.send(&agentv1.AgentMessage{
		RequestId: id,
		Payload: &agentv1.AgentMessage_CheckResult{
			CheckResult: &agentv1.CheckResult{
				CheckId:    result.CheckID,
				Status:     string(result.Status),
				Summary:    result.Summary,
				DurationMs: result.DurationMS,
				Details:    details,
			},
		},
	})
}

func acceptedStatuses(codes []int32) []int {
	accepted := make([]int, 0, len(codes))
	for _, code := range codes {
		accepted = append(accepted, int(code))
	}
	return accepted
}
