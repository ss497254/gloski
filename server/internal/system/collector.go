// Package system collects Linux host statistics and the process list for
// heartbeats and the dashboard.
package system

import (
	"bufio"
	"fmt"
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

	// Disk usage is read in its own goroutine so a blocked statfs cannot
	// stall a collection. readDisks is swapped in tests.
	readDisks   func() []DiskStats
	diskPending chan []DiskStats // a reading still in flight, or nil
	diskStuck   bool             // that reading already missed its deadline
	lastDisks   []DiskStats
}

// NewCollector creates a stats collector and takes the first baseline reading
// that later rates are measured against.
func NewCollector() *Collector {
	c := &Collector{readDisks: readDiskStats}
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

	// Hostname
	if hostname, err := os.Hostname(); err == nil {
		stats.Hostname = hostname
	}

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
			continue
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

// getMemoryAndSwapStats reads both memory and swap stats from /proc/meminfo in a single read
func (c *Collector) getMemoryAndSwapStats() (MemoryStats, SwapStats) {
	memStats := MemoryStats{}
	swapStats := SwapStats{}

	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return memStats, swapStats
	}
	defer file.Close()

	memInfo := make(map[string]uint64)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) >= 2 {
			key := strings.TrimSuffix(fields[0], ":")
			value, _ := strconv.ParseUint(fields[1], 10, 64)
			memInfo[key] = value * 1024 // Convert KB to bytes
		}
	}

	// Memory stats
	memStats.Total = memInfo["MemTotal"]
	memStats.Free = memInfo["MemFree"]
	memStats.Available = memInfo["MemAvailable"]
	memStats.Buffers = memInfo["Buffers"]
	memStats.Cached = memInfo["Cached"]
	// MemAvailable counts reclaimable buffers and cache as free, so it — not
	// MemFree — is the right basis for "used". /proc reports it <= MemTotal.
	memStats.Used = memStats.Total - memStats.Available

	if memStats.Total > 0 {
		memStats.UsedPercent = float64(memStats.Used) / float64(memStats.Total) * 100
	}

	// Swap stats
	swapStats.Total = memInfo["SwapTotal"]
	swapStats.Free = memInfo["SwapFree"]
	swapStats.Used = swapStats.Total - swapStats.Free
	if swapStats.Total > 0 {
		swapStats.UsedPercent = float64(swapStats.Used) / float64(swapStats.Total) * 100
	}

	return memStats, swapStats
}

// disks returns current disk usage, or the last known usage if the reading
// does not finish within wait. A reading that is stuck is left running and
// only checked, never waited for again, so one dead device costs one delay
// and one goroutine, not one per collection.
func (c *Collector) disks(wait time.Duration) []DiskStats {
	if c.diskPending == nil {
		pending := make(chan []DiskStats, 1)
		read := c.readDisks
		go func() { pending <- read() }()
		c.diskPending = pending
		c.diskStuck = false
	}
	if c.diskStuck {
		wait = 0
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case disks := <-c.diskPending:
		c.diskPending = nil
		c.diskStuck = false
		c.lastDisks = disks
	case <-timer.C:
		c.diskStuck = true
	}
	return c.lastDisks
}

// readDiskStats reads usage for every mounted block device.
func readDiskStats() []DiskStats {
	var disks []DiskStats

	file, err := os.Open("/proc/mounts")
	if err != nil {
		return disks
	}
	defer file.Close()

	seen := make(map[string]bool)
	scanner := bufio.NewScanner(file)

	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 3 {
			continue
		}

		device := fields[0]
		mountPoint := fields[1]
		fsType := fields[2]

		// Skip virtual filesystems
		if !strings.HasPrefix(device, "/dev/") {
			continue
		}

		// Skip duplicates
		if seen[device] {
			continue
		}
		seen[device] = true

		// Get disk usage via statfs
		var stat StatFS
		if err := Statfs(mountPoint, &stat); err != nil {
			continue
		}

		total := stat.Blocks * uint64(stat.Bsize)
		free := stat.Bfree * uint64(stat.Bsize)
		used := total - free

		usedPercent := float64(0)
		if total > 0 {
			usedPercent = float64(used) / float64(total) * 100
		}

		disks = append(disks, DiskStats{
			Device:      device,
			MountPoint:  mountPoint,
			FSType:      fsType,
			Total:       total,
			Used:        used,
			Free:        free,
			UsedPercent: usedPercent,
		})
	}

	return disks
}

func (c *Collector) getNetworkStats() NetStats {
	current := c.readNetworkStats()
	elapsed := time.Since(c.prevNetTime).Seconds()
	if elapsed > 0 && c.prevNet.TotalRx > 0 {
		current.RxRate = byteRate(current.TotalRx, c.prevNet.TotalRx, elapsed)
		current.TxRate = byteRate(current.TotalTx, c.prevNet.TotalTx, elapsed)

		prevByName := make(map[string]NetInterface, len(c.prevNet.Interfaces))
		for _, iface := range c.prevNet.Interfaces {
			prevByName[iface.Name] = iface
		}
		for i := range current.Interfaces {
			if prev, ok := prevByName[current.Interfaces[i].Name]; ok {
				current.Interfaces[i].RxRate = byteRate(current.Interfaces[i].RxBytes, prev.RxBytes, elapsed)
				current.Interfaces[i].TxRate = byteRate(current.Interfaces[i].TxBytes, prev.TxBytes, elapsed)
			}
		}
	}

	c.prevNet = current
	c.prevNetTime = time.Now()
	return current
}

func (c *Collector) readNetworkStats() NetStats {
	stats := NetStats{
		Interfaces: []NetInterface{},
	}

	file, err := os.Open("/proc/net/dev")
	if err != nil {
		return stats
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		if lineNum <= 2 {
			continue // Skip header lines
		}

		line := scanner.Text()
		colonIdx := strings.Index(line, ":")
		if colonIdx < 0 {
			continue
		}

		name := strings.TrimSpace(line[:colonIdx])
		fields := strings.Fields(line[colonIdx+1:])

		if len(fields) < 10 {
			continue
		}

		// Skip loopback
		if name == "lo" {
			continue
		}

		rxBytes, _ := strconv.ParseUint(fields[0], 10, 64)
		rxPkts, _ := strconv.ParseUint(fields[1], 10, 64)
		txBytes, _ := strconv.ParseUint(fields[8], 10, 64)
		txPkts, _ := strconv.ParseUint(fields[9], 10, 64)

		// Check if interface is up
		up := false
		if flagsData, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/operstate", name)); err == nil {
			up = strings.TrimSpace(string(flagsData)) == "up"
		}

		iface := NetInterface{
			Name:    name,
			RxBytes: rxBytes,
			TxBytes: txBytes,
			RxPkts:  rxPkts,
			TxPkts:  txPkts,
			Up:      up,
		}

		stats.Interfaces = append(stats.Interfaces, iface)
		stats.TotalRx += rxBytes
		stats.TotalTx += txBytes
	}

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
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}

	count := 0
	for _, entry := range entries {
		if entry.IsDir() {
			if _, err := strconv.Atoi(entry.Name()); err == nil {
				count++
			}
		}
	}

	return count
}
