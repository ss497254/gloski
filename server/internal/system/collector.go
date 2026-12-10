// Package system collects Linux host statistics and the process list for
// heartbeats and the dashboard.
package system

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// minCollectGap is the shortest interval a CPU or network rate is measured
// over. Two collections closer than this return the same snapshot, because a
// rate computed over a few milliseconds is noise.
const minCollectGap = time.Second

// diskReadTimeout is how long one collection waits for the disk reading.
// statfs can block for as long as a failing or vanished device takes to
// answer; a heartbeat must not wait with it.
const diskReadTimeout = 2 * time.Second

// Collector reads host statistics on demand. Rates (CPU, network) are measured
// between two consecutive collections, so the caller's cadence is the sample
// window: the agent collects once per heartbeat.
type Collector struct {
	mu       sync.Mutex
	latest   *Stats
	latestAt time.Time

	// For CPU delta calculation
	prevCPU     CPUTimes
	prevCores   []CPUTimes
	prevNet     NetStats
	prevNetTime time.Time

	// Cached CPU model (doesn't change at runtime)
	cpuModel string
	// Cached once, like the CPU model; a hostname change needs a restart of
	// the agent to notice, which is also when everything else re-reads.
	hostname string

	// Disk usage is read in its own goroutine so a blocked statfs cannot
	// stall a collection. readDisks is swapped in tests.
	readDisks   func() []DiskStats
	diskPending chan []DiskStats // a reading still in flight, or nil
	diskStuck   bool             // that reading already missed its deadline
	lastDisks   []DiskStats
	lastDisksAt time.Time

	// Link state per interface, refreshed at most once a minute: operstate
	// changes rarely, but the file is opened per interface per collection.
	ifaceUp map[string]ifaceUpState
}

type ifaceUpState struct {
	up bool
	at time.Time
}

// NewCollector creates a stats collector and takes the first baseline reading
// that later rates are measured against.
func NewCollector() *Collector {
	c := &Collector{readDisks: readDiskStats, ifaceUp: make(map[string]ifaceUpState)}
	c.hostname, _ = os.Hostname()
	// Cache CPU model name (static, doesn't change)
	if data, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "model name") {
				parts := strings.SplitN(line, ":", 2)
				if len(parts) == 2 {
					c.cpuModel = strings.TrimSpace(parts[1])
					break
				}
			}
		}
	}
	c.prevCPU, c.prevCores, _ = c.readCPUTimes()
	c.prevNet = c.readNetworkStats()
	c.prevNetTime = time.Now()
	return c
}

// Collect returns a fresh snapshot, or the previous one if it is less than
// minCollectGap old.
func (c *Collector) Collect() *Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.latest != nil && time.Since(c.latestAt) < minCollectGap {
		return c.latest
	}
	c.latest = c.collect()
	c.latestAt = time.Now()
	return c.latest
}

// Latest returns the last snapshot without reading the host again. It is nil
// until Collect has run once.
func (c *Collector) Latest() *Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.latest
}

func (c *Collector) collect() *Stats {
	stats := &Stats{
		Platform:   runtime.GOOS + "/" + runtime.GOARCH,
		GoRoutines: runtime.NumGoroutine(),
	}

	// Hostname (cached at construction; retried until one succeeds)
	if c.hostname == "" {
		c.hostname, _ = os.Hostname()
	}
	stats.Hostname = c.hostname

	// CPU info
	stats.CPU = c.getCPUStats()

	// Memory and Swap (read from same file)
	stats.Memory, stats.Swap = c.getMemoryAndSwapStats()

	// Disks
	stats.Disks = c.disks(diskReadTimeout)

	// Network
	stats.Network = c.getNetworkStats()

	// Load average
	stats.LoadAvg = c.getLoadAvg()

	// Uptime and boot time
	stats.Uptime, stats.BootTime = c.getUptime()

	// Process count
	stats.Processes = c.getProcessCount()

	return stats
}

func (c *Collector) getLoadAvg() LoadAvg {
	var load LoadAvg

	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return load
	}

	fields := strings.Fields(string(data))
	if len(fields) >= 3 {
		load.Load1, _ = strconv.ParseFloat(fields[0], 64)
		load.Load5, _ = strconv.ParseFloat(fields[1], 64)
		load.Load15, _ = strconv.ParseFloat(fields[2], 64)
	}

	return load
}

func (c *Collector) getUptime() (int64, int64) {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, 0
	}

	fields := strings.Fields(string(data))
	if len(fields) < 1 {
		return 0, 0
	}

	uptime, _ := strconv.ParseFloat(fields[0], 64)
	bootTime := time.Now().Unix() - int64(uptime)

	return int64(uptime), bootTime
}

func byteRate(current, previous uint64, elapsed float64) float64 {
	if elapsed <= 0 {
		return 0
	}
	delta, ok := counterDelta(current, previous)
	if !ok {
		return 0
	}
	return float64(delta) / elapsed
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func (c *Collector) getProcessCount() int {
	// Readdirnames skips the sort and DirEntry materialisation ReadDir does;
	// all that matters here is counting numeric (PID) names.
	file, err := os.Open("/proc")
	if err != nil {
		return 0
	}
	defer file.Close()
	names, err := file.Readdirnames(-1)
	if err != nil {
		return 0
	}
	count := 0
	for _, name := range names {
		if len(name) > 0 && name[0] >= '0' && name[0] <= '9' {
			if _, err := strconv.Atoi(name); err == nil {
				count++
			}
		}
	}
	return count
}
