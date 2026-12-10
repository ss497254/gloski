package system

import (
	"bufio"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// CPU times from /proc/stat and the usage rates derived from successive
// readings. Rates are only meaningful between two collections, which is
// why the Collector keeps the previous reading (see collector.go).

func (c *Collector) getCPUStats() CPUStats {
	stats := CPUStats{
		Cores:     runtime.NumCPU(),
		ModelName: c.cpuModel,
	}

	// Calculate CPU usage
	current, cores, err := c.readCPUTimes()
	if err != nil {
		return stats
	}

	stats = cpuStatsFromTimes(current, c.prevCPU, cores, c.prevCores)
	stats.Cores = runtime.NumCPU()
	stats.ModelName = c.cpuModel

	// Always advance the baseline, including after a rollback, so the next
	// sample measures a fresh interval instead of repeating the bad delta.
	c.prevCPU = current
	c.prevCores = cores

	return stats
}

// cpuStatsFromTimes turns two CPU snapshots into percentages. A counter can
// move backwards when a VM is reset or a kernel counter wraps; treating that as
// a negative delta produces a huge bogus usage value. On rollback this returns
// zero values rather than a percentage.
func cpuStatsFromTimes(current, previous CPUTimes, cores, prevCores []CPUTimes) CPUStats {
	var stats CPUStats

	totalDelta, ok := counterDelta(current.Total, previous.Total)
	if !ok || totalDelta == 0 {
		return stats
	}

	stats.User = percentDelta(current.User, previous.User, totalDelta)
	stats.System = percentDelta(current.System, previous.System, totalDelta)
	stats.Idle = percentDelta(current.Idle, previous.Idle, totalDelta)
	stats.IOWait = percentDelta(current.IOWait, previous.IOWait, totalDelta)
	stats.UsagePercent = clampPercent(100 - stats.Idle)

	// Per-core deltas for the btop-style view.
	stats.PerCore = make([]float64, len(cores))
	for i := range cores {
		if i >= len(prevCores) {
			break
		}
		delta, ok := counterDelta(cores[i].Total, prevCores[i].Total)
		if !ok || delta == 0 {
			continue
		}
		idle := percentDelta(cores[i].Idle, prevCores[i].Idle, delta)
		stats.PerCore[i] = clampPercent(100 - idle)
	}

	return stats
}

// counterDelta reports the increase between two monotonic counters. A decrease
// means the counter was reset or wrapped, so no rate can be computed.
func counterDelta(current, previous uint64) (uint64, bool) {
	if current < previous {
		return 0, false
	}
	return current - previous, true
}

func percentDelta(current, previous, total uint64) float64 {
	delta, ok := counterDelta(current, previous)
	if !ok || total == 0 {
		return 0
	}
	return float64(delta) / float64(total) * 100
}

func (c *Collector) readCPUTimes() (CPUTimes, []CPUTimes, error) {
	var total CPUTimes
	var cores []CPUTimes

	file, err := os.Open("/proc/stat")
	if err != nil {
		return total, nil, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "cpu") {
			// CPU lines come first; everything after (intr, ctxt, ...) is
			// not used here, so stop instead of scanning the whole file.
			break
		}
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}

		times := parseCPULine(fields)
		if fields[0] == "cpu" {
			total = times
			continue
		}
		// cpu0, cpu1, ... in /proc/stat order.
		cores = append(cores, times)
	}

	return total, cores, nil
}

func parseCPULine(fields []string) CPUTimes {
	var times CPUTimes
	times.User, _ = strconv.ParseUint(fields[1], 10, 64)
	times.Nice, _ = strconv.ParseUint(fields[2], 10, 64)
	times.System, _ = strconv.ParseUint(fields[3], 10, 64)
	times.Idle, _ = strconv.ParseUint(fields[4], 10, 64)
	times.IOWait, _ = strconv.ParseUint(fields[5], 10, 64)
	times.IRQ, _ = strconv.ParseUint(fields[6], 10, 64)
	times.SoftIRQ, _ = strconv.ParseUint(fields[7], 10, 64)
	if len(fields) >= 9 {
		times.Steal, _ = strconv.ParseUint(fields[8], 10, 64)
	}
	times.Total = times.User + times.Nice + times.System + times.Idle +
		times.IOWait + times.IRQ + times.SoftIRQ + times.Steal
	return times
}
