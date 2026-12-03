package checks

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// HistoryLimit is how many results are kept per (check, device) pair.
const HistoryLimit = 20

// probeCheckPrefix marks the check IDs that belong to configured probes.
const probeCheckPrefix = "connect_"

type pairKey struct {
	checkID  string
	deviceID string
}

// Store keeps check results in memory. Nothing is written to disk: results
// start empty after a master restart and fill again as checks run.
type Store struct {
	mu sync.Mutex
	// runs holds each pair's results in the order they were saved.
	runs map[pairKey][]Result
}

// NewStore creates an empty in-memory check result store.
func NewStore() *Store {
	return &Store{runs: make(map[pairKey][]Result)}
}

// Save records one run of a check, keeping the newest HistoryLimit runs of
// its (check, device) pair.
func (s *Store) Save(_ context.Context, result Result) error {
	if result.Details == nil {
		result.Details = []Detail{}
	}
	result.RanAt = result.RanAt.UTC()
	key := pairKey{result.CheckID, result.DeviceID}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[key] = keepNewest(append(s.runs[key], result), HistoryLimit)
	return nil
}

// keepNewest returns the newest keep runs of one pair. Newest means the
// latest RanAt; among equal times, the one saved last.
func keepNewest(runs []Result, keep int) []Result {
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].RanAt.Before(runs[j].RanAt) })
	if len(runs) <= keep {
		return runs
	}
	return append([]Result(nil), runs[len(runs)-keep:]...)
}

// fresh returns a copy of result with staleness computed for now.
func fresh(result Result) Result {
	result.Details = append([]Detail(nil), result.Details...)
	result.RefreshStale(time.Now())
	return result
}

// Latest returns the most recent result for one check on one device.
func (s *Store) Latest(_ context.Context, checkID, deviceID string) (Result, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	runs := s.runs[pairKey{checkID, deviceID}]
	if len(runs) == 0 {
		return Result{}, false, nil
	}
	return fresh(runs[len(runs)-1]), true, nil
}

// latestWhere returns the newest result of every pair that match accepts.
func (s *Store) latestWhere(match func(pairKey) bool) []Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	results := []Result{}
	for key, runs := range s.runs {
		if len(runs) > 0 && match(key) {
			results = append(results, fresh(runs[len(runs)-1]))
		}
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].DeviceID != results[j].DeviceID {
			return results[i].DeviceID < results[j].DeviceID
		}
		return results[i].CheckID < results[j].CheckID
	})
	return results
}

// LatestForDevice returns one result per check, sorted by check ID.
func (s *Store) LatestForDevice(_ context.Context, deviceID string) ([]Result, error) {
	return s.latestWhere(func(key pairKey) bool { return key.deviceID == deviceID }), nil
}

// LatestForAllDevices returns one result per (check, device) pair across the
// fleet, sorted by device then check. Staleness is recomputed on read like
// every other result query.
func (s *Store) LatestForAllDevices(_ context.Context) ([]Result, error) {
	return s.latestWhere(func(pairKey) bool { return true }), nil
}

// History returns the last limit results for one check on one device, newest
// first.
func (s *Store) History(_ context.Context, checkID, deviceID string, limit int) ([]Result, error) {
	if limit <= 0 {
		limit = HistoryLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	runs := s.runs[pairKey{checkID, deviceID}]
	results := []Result{}
	for i := len(runs) - 1; i >= 0 && len(results) < limit; i-- {
		results = append(results, fresh(runs[i]))
	}
	return results, nil
}

// Prune keeps only the newest keep results per (check, device) pair and
// returns how many were dropped.
func (s *Store) Prune(_ context.Context, keep int) (int64, error) {
	if keep < 1 {
		keep = HistoryLimit
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var dropped int64
	for key, runs := range s.runs {
		kept := keepNewest(runs, keep)
		dropped += int64(len(runs) - len(kept))
		s.runs[key] = kept
	}
	return dropped, nil
}

// dropWhere removes every pair that match accepts and returns how many
// results went with them.
func (s *Store) dropWhere(match func(pairKey) bool) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var dropped int64
	for key, runs := range s.runs {
		if match(key) {
			dropped += int64(len(runs))
			delete(s.runs, key)
		}
	}
	return dropped
}

// DeleteDevice removes every check result belonging to a device. Call it when
// a device is deleted so the matrix does not keep its verdicts.
func (s *Store) DeleteDevice(_ context.Context, deviceID string) (int64, error) {
	return s.dropWhere(func(key pairKey) bool { return key.deviceID == deviceID }), nil
}

// PruneUnknownChecks removes results for probe check IDs that are no longer
// configured, for example after a probe target changes and its stable ID moves.
// An empty active set is only a full prune when pruneAll is set: shell checks
// also live here and must survive.
func (s *Store) PruneUnknownChecks(_ context.Context, activeCheckIDs []string, pruneAll bool) (int64, error) {
	if len(activeCheckIDs) == 0 && !pruneAll {
		return 0, nil
	}
	active := make(map[string]bool, len(activeCheckIDs))
	for _, id := range activeCheckIDs {
		active[id] = true
	}
	return s.dropWhere(func(key pairKey) bool {
		return strings.HasPrefix(key.checkID, probeCheckPrefix) && !active[key.checkID]
	}), nil
}
