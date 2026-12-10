// Package metrics keeps a bounded 1-hour window of device metrics in the
// master's memory. Samples are added from the heartbeat path, at most once per
// sample interval, and expired ones are dropped on write and during
// maintenance.
package metrics

import (
	"context"
	"sort"
	"sync"
	"time"
)

const (
	// SampleInterval is the shortest gap between two kept samples of one
	// device. Heartbeats may arrive every 2s during live viewing; only one in
	// every few is kept.
	SampleInterval = 10 * time.Second

	// MaxRetention is the longest window of metric history kept by the master.
	// Samples older than this are dropped on write and during maintenance.
	MaxRetention = time.Hour

	defaultRange = MaxRetention
	defaultLimit = 10000

	// MaxHistoryLimit is the largest number of samples a history query may
	// request. The HTTP handler rejects anything above it.
	MaxHistoryLimit = 20000
)

// Sample is one metric value for one device at one instant.
type Sample struct {
	DeviceID string    `json:"device_id"`
	Metric   string    `json:"metric"`
	TS       time.Time `json:"ts"`
	Value    float64   `json:"value"`
}

// Store keeps metric samples in memory. Nothing is written to disk: history
// starts empty after a master restart.
type Store struct {
	// mu guards series and makes the check-then-append atomic across
	// overlapping heartbeat handlers, for example when an agent reconnects
	// while its old stream is still winding down.
	mu sync.Mutex
	// series holds each device's samples per metric, oldest first.
	series map[string]map[string][]Sample
	// lastWrite is when each device last had a sample kept, so the heartbeat
	// path can skip building samples entirely between due recordings.
	lastWrite map[string]time.Time
}

// NewStore creates an empty in-memory metric history store.
func NewStore() *Store {
	return &Store{
		series:    make(map[string]map[string][]Sample),
		lastWrite: make(map[string]time.Time),
	}
}

// Due reports whether a recording for deviceID at ts would keep anything at
// the device level: nothing was ever kept, or the last kept sample is at
// least one SampleInterval old. Record still throttles per metric; this is
// the cheap pre-check that lets callers skip building samples on the
// (majority) heartbeats in between.
func (s *Store) Due(deviceID string, ts time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last, ok := s.lastWrite[deviceID]
	return !ok || !ts.Before(last.Add(SampleInterval))
}

// Record keeps the samples that are due for a device. Each (device, metric)
// is throttled independently: a metric that first appears mid-interval must
// not be dropped just because its peers were sampled a moment earlier. It
// returns whether anything was kept.
func (s *Store) Record(_ context.Context, deviceID string, ts time.Time, samples []Sample) (bool, error) {
	if len(samples) == 0 || deviceID == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ts = ts.UTC()
	throttle := ts.Add(-SampleInterval)
	expired := ts.Add(-MaxRetention)

	device := s.series[deviceID]
	if device == nil {
		device = make(map[string][]Sample)
		s.series[deviceID] = device
	}
	wrote := false
	seen := make(map[string]bool, len(samples)) // dedupes within one batch
	for _, sample := range samples {
		if sample.Metric == "" || seen[sample.Metric] {
			continue
		}
		seen[sample.Metric] = true
		kept := device[sample.Metric]
		if n := len(kept); n > 0 && kept[n-1].TS.After(throttle) {
			continue
		}
		kept = append(dropBefore(kept, expired), Sample{DeviceID: deviceID, Metric: sample.Metric, TS: ts, Value: sample.Value})
		device[sample.Metric] = kept
		wrote = true
	}
	if wrote {
		s.lastWrite[deviceID] = ts
	}
	return wrote, nil
}

// dropBefore removes the samples older than cutoff from an oldest-first
// series. It copies when it drops so the backing array does not grow forever.
func dropBefore(series []Sample, cutoff time.Time) []Sample {
	first := 0
	for first < len(series) && series[first].TS.Before(cutoff) {
		first++
	}
	if first == 0 {
		return series
	}
	return append([]Sample(nil), series[first:]...)
}

// History returns samples in chronological order, ready for a chart. An empty
// metric returns every metric for the device. The range is capped to
// MaxRetention and the sample count is bounded; when the bound cuts, the
// newest samples are kept so charts do not go stale.
func (s *Store) History(_ context.Context, deviceID, metric string, within time.Duration, limit int) ([]Sample, error) {
	if within <= 0 || within > MaxRetention {
		within = defaultRange
	}
	if limit <= 0 || limit > MaxHistoryLimit {
		limit = defaultLimit
	}
	since := time.Now().UTC().Add(-within)

	s.mu.Lock()
	samples := []Sample{}
	for name, series := range s.series[deviceID] {
		if metric != "" && name != metric {
			continue
		}
		for _, sample := range series {
			if !sample.TS.Before(since) {
				samples = append(samples, sample)
			}
		}
	}
	s.mu.Unlock()

	sort.Slice(samples, func(i, j int) bool {
		if !samples[i].TS.Equal(samples[j].TS) {
			return samples[i].TS.Before(samples[j].TS)
		}
		return samples[i].Metric < samples[j].Metric
	})
	if len(samples) > limit {
		samples = samples[len(samples)-limit:]
	}
	return samples, nil
}

// Thin drops samples older than MaxRetention across all devices, including
// offline or removed ones, and returns how many were dropped.
func (s *Store) Thin(_ context.Context, now time.Time) (int64, error) {
	cutoff := now.UTC().Add(-MaxRetention)
	s.mu.Lock()
	defer s.mu.Unlock()
	var dropped int64
	for deviceID, device := range s.series {
		for name, series := range device {
			kept := dropBefore(series, cutoff)
			dropped += int64(len(series) - len(kept))
			if len(kept) == 0 {
				delete(device, name)
				continue
			}
			device[name] = kept
		}
		if len(device) == 0 {
			delete(s.series, deviceID)
		}
	}
	return dropped, nil
}

// DeleteDevice drops every sample of a removed device.
func (s *Store) DeleteDevice(deviceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.series, deviceID)
	delete(s.lastWrite, deviceID)
}
