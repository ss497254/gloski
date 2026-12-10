package master

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/config"
	"github.com/ss497254/gloski/internal/fleet"
	"github.com/ss497254/gloski/internal/httpapi"
	"github.com/ss497254/gloski/internal/logger"
)

// probeIdleAfter is how long the dashboard may be unused before scheduled
// probes stop. It only gates native probes; heartbeats and metric sampling
// continue.
const (
	probeIdleAfter = 3 * time.Minute
	// A probe's own timeout must fit inside the master's request deadline.
	maxProbeTimeout = 9 * time.Second
)

func (t *Tower) touchStatsAccess() {
	t.statsMu.Lock()
	t.lastStatsAccess = time.Now()
	t.statsMu.Unlock()
}

func (t *Tower) probesActive() bool {
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	return !t.lastStatsAccess.IsZero() && time.Since(t.lastStatsAccess) <= probeIdleAfter
}

// probeRunner schedules native probes from the heartbeat hook. It never opens
// a second channel; results go through the checks store like every other check.
type probeRunner struct {
	mu   sync.Mutex
	defs []checks.Definition
	// ids[i] is defs[i]'s stable check ID, computed once at construction:
	// run() is called on every heartbeat and StableID hashes and sorts.
	ids      []string
	due      map[string]time.Time
	agg      map[string]*checks.Aggregator
	runCheck func(ctx context.Context, deviceID string, definition checks.Definition) (checks.Result, error)
}

func newProbeRunner(defs []checks.Definition, runCheck func(context.Context, string, checks.Definition) (checks.Result, error)) *probeRunner {
	ids := make([]string, len(defs))
	for i, definition := range defs {
		ids[i] = definition.ID()
	}
	return &probeRunner{
		defs:     defs,
		ids:      ids,
		due:      make(map[string]time.Time),
		agg:      make(map[string]*checks.Aggregator),
		runCheck: runCheck,
	}
}

func probeKey(deviceID, checkID string) string {
	return deviceID + "\x00" + checkID
}

// run sends the probes that are due for one device, aggregates each result and
// saves one bounded result per interval.
func (p *probeRunner) run(ctx context.Context, deviceID string, store *checks.Store) {
	now := time.Now()
	type dueProbe struct {
		definition checks.Definition
		id         string
	}
	var due []dueProbe
	p.mu.Lock()
	for i, definition := range p.defs {
		key := probeKey(deviceID, p.ids[i])
		if now.Before(p.due[key]) {
			continue
		}
		p.due[key] = now.Add(definition.Interval)
		due = append(due, dueProbe{definition: definition, id: p.ids[i]})
	}
	p.mu.Unlock()

	for _, probe := range due {
		definition := probe.definition
		result, err := p.runCheck(ctx, deviceID, definition)
		if err != nil {
			logger.Warn("Probe %s on %s failed: %v", probe.id, deviceID, err)
			continue
		}
		key := probeKey(deviceID, probe.id)
		p.mu.Lock()
		aggregator := p.agg[key]
		if aggregator == nil {
			aggregator = &checks.Aggregator{}
			p.agg[key] = aggregator
		}
		aggregated := aggregator.Add(result, time.Now())
		p.mu.Unlock()
		if err := store.Save(ctx, aggregated); err != nil {
			logger.Warn("Could not save probe %s for %s: %v", probe.id, deviceID, err)
		}
	}
}

// probeDeviceResult is one device's latest result for a probe definition.
type probeDeviceResult struct {
	DeviceID   string     `json:"device_id"`
	DeviceName string     `json:"device_name"`
	Online     bool       `json:"online"`
	Status     string     `json:"status,omitempty"`
	Summary    string     `json:"summary,omitempty"`
	RanAt      *time.Time `json:"ran_at,omitempty"`
	DurationMS int64      `json:"duration_ms,omitempty"`
	Stale      bool       `json:"stale,omitempty"`
}

// probeSummary is one configured probe with every device's latest result:
// the definition a person can edit in Settings, beside what it last said.
type probeSummary struct {
	ID         string              `json:"id"`
	Kind       string              `json:"kind"`
	Target     string              `json:"target"`
	Interval   string              `json:"interval"`
	Timeout    string              `json:"timeout"`
	Accepted   []int               `json:"accepted,omitempty"`
	SkipVerify bool                `json:"skip_verify,omitempty"`
	Devices    []probeDeviceResult `json:"devices"`
}

func (t *Tower) handleListProbes(w http.ResponseWriter, r *http.Request) {
	definitions := probeDefinitions(t.currentProbes())
	devices, err := t.registry.List()
	if err != nil {
		httpapi.InternalError(w, "failed to load devices", err.Error())
		return
	}
	results, err := t.checkStore.LatestForAllDevices(r.Context())
	if err != nil {
		logger.Warn("Could not load probe results: %v", err)
		results = nil
	}
	latest := make(map[[2]string]checks.Result, len(results))
	for _, result := range results {
		latest[[2]string{result.DeviceID, result.CheckID}] = result
	}
	summaries := make([]probeSummary, 0, len(definitions))
	for _, def := range definitions {
		summary := probeSummary{
			ID: def.ID(), Kind: string(def.Kind), Target: def.Target,
			Interval: def.Interval.String(), Timeout: def.Timeout.String(),
			Accepted: def.Accepted, SkipVerify: def.SkipVerify,
			Devices: []probeDeviceResult{},
		}
		for _, device := range devices {
			entry := probeDeviceResult{
				DeviceID: device.ID, DeviceName: device.Name,
				Online: device.Status == fleet.StatusOnline,
			}
			if result, ok := latest[[2]string{device.ID, def.ID()}]; ok {
				entry.Status = string(result.Status)
				entry.Summary = result.Summary
				entry.RanAt = &result.RanAt
				entry.DurationMS = result.DurationMS
				entry.Stale = result.Stale
			}
			summary.Devices = append(summary.Devices, entry)
		}
		summaries = append(summaries, summary)
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"probes": summaries})
}

type runProbeRequest struct {
	CheckID   string   `json:"check_id"`
	DeviceIDs []string `json:"device_ids,omitempty"`
}

type probeRunResult struct {
	DeviceID string `json:"device_id"`
	Status   string `json:"status,omitempty"`
	Summary  string `json:"summary,omitempty"`
	Error    string `json:"error,omitempty"`
}

// handleRunProbe runs one configured probe now on the chosen devices (all
// of them when none are chosen) through the same agent check path the
// scheduler uses, and stores the fresh result immediately.
func (t *Tower) handleRunProbe(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[runProbeRequest](w, r, 64<<10)
	if !ok {
		return
	}
	var definition *checks.Definition
	for _, def := range probeDefinitions(t.currentProbes()) {
		if def.ID() == body.CheckID {
			d := def
			definition = &d
			break
		}
	}
	if definition == nil {
		httpapi.BadRequest(w, "unknown probe check_id")
		return
	}
	devices, err := t.registry.List()
	if err != nil {
		httpapi.InternalError(w, "failed to load devices", err.Error())
		return
	}
	wanted := map[string]bool{}
	for _, id := range body.DeviceIDs {
		wanted[id] = true
	}
	results := []probeRunResult{}
	for _, device := range devices {
		if len(wanted) > 0 && !wanted[device.ID] {
			continue
		}
		result, err := t.agentService.Check(r.Context(), device.ID, *definition)
		if err != nil {
			results = append(results, probeRunResult{DeviceID: device.ID, Error: err.Error()})
			continue
		}
		result.RefreshStale(time.Now())
		if err := t.checkStore.Save(r.Context(), result); err != nil {
			logger.Warn("Could not save probe run %s for %s: %v", definition.ID(), device.ID, err)
		}
		results = append(results, probeRunResult{
			DeviceID: device.ID, Status: string(result.Status), Summary: result.Summary,
		})
	}
	httpapi.SuccessWithMessage(w, map[string]interface{}{"results": results})
}

// probeDefinitions converts configured probes, skipping bad entries with a
// plain reason rather than guessing what the operator meant. The Settings
// page refuses bad entries up front; this covers the config file and
// environment.
func probeDefinitions(configured []config.ProbeDefinition) []checks.Definition {
	definitions := make([]checks.Definition, 0, len(configured))
	for _, item := range configured {
		definition, err := probeDefinition(item)
		if err != nil {
			logger.Warn("Skipping %s probe %q: %v", item.Kind, item.Target, err)
			continue
		}
		definitions = append(definitions, definition)
	}
	return definitions
}

// probeDefinition converts one configured probe or says why it cannot.
func probeDefinition(item config.ProbeDefinition) (checks.Definition, error) {
	kind := checks.ProbeKind(strings.ToLower(strings.TrimSpace(item.Kind)))
	switch kind {
	case checks.ProbeTCP, checks.ProbeHTTP, checks.ProbeDNS, checks.ProbeTLS:
	default:
		return checks.Definition{}, fmt.Errorf("unknown kind %q (use tcp, http, dns or tls)", item.Kind)
	}
	if strings.TrimSpace(item.Target) == "" {
		return checks.Definition{}, errors.New("no target")
	}
	definition := checks.Definition{
		Kind:       kind,
		Target:     item.Target,
		Accepted:   item.Accepted,
		SkipVerify: item.SkipVerify,
	}
	definition.Interval = checks.DefaultProbeInterval
	if item.Interval != "" {
		interval, err := time.ParseDuration(item.Interval)
		if err != nil || interval <= 0 {
			return checks.Definition{}, fmt.Errorf("bad interval %q (use a duration such as 5m)", item.Interval)
		}
		definition.Interval = interval
	}
	definition.Timeout = checks.DefaultProbeTimeout
	if item.Timeout != "" {
		timeout, err := time.ParseDuration(item.Timeout)
		if err != nil || timeout <= 0 {
			return checks.Definition{}, fmt.Errorf("bad timeout %q (use a duration such as 5s)", item.Timeout)
		}
		if timeout > maxProbeTimeout {
			logger.Warn("Clamping %s probe %s timeout to %s", kind, item.Target, maxProbeTimeout)
			timeout = maxProbeTimeout
		}
		definition.Timeout = timeout
	}
	return definition, nil
}
