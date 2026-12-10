package system

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

// Memory and swap totals from /proc/meminfo (one read for both).

// getMemoryAndSwapStats reads both memory and swap stats from /proc/meminfo in a single read
func (c *Collector) getMemoryAndSwapStats() (MemoryStats, SwapStats) {
	memStats := MemoryStats{}
	swapStats := SwapStats{}

	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return memStats, swapStats
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		value, _ := strconv.ParseUint(fields[1], 10, 64)
		value *= 1024 // KB to bytes
		switch strings.TrimSuffix(fields[0], ":") {
		case "MemTotal":
			memStats.Total = value
		case "MemFree":
			memStats.Free = value
		case "MemAvailable":
			memStats.Available = value
		case "Buffers":
			memStats.Buffers = value
		case "Cached":
			memStats.Cached = value
		case "SwapTotal":
			swapStats.Total = value
		case "SwapFree":
			swapStats.Free = value
		}
	}
	// MemAvailable counts reclaimable buffers and cache as free, so it — not
	// MemFree — is the right basis for "used". /proc reports it <= MemTotal.
	memStats.Used = memStats.Total - memStats.Available

	if memStats.Total > 0 {
		memStats.UsedPercent = float64(memStats.Used) / float64(memStats.Total) * 100
	}

	// Swap stats
	swapStats.Used = swapStats.Total - swapStats.Free
	if swapStats.Total > 0 {
		swapStats.UsedPercent = float64(swapStats.Used) / float64(swapStats.Total) * 100
	}

	return memStats, swapStats
}
