package system

import (
	"bufio"
	"os"
	"strings"
	"time"
)

// Disk usage via statfs (statfs_linux.go). Readings run in their own
// goroutine so a blocked statfs cannot stall a collection.

// disks returns current disk usage, or the last known usage if the reading
// does not finish within wait. A reading that is stuck is left running and
// only checked, never waited for again, so one dead device costs one delay
// and one goroutine, not one per collection.
const diskCacheTTL = 30 * time.Second

func (c *Collector) disks(wait time.Duration) []DiskStats {
	// Mounts and usage move slowly; a fresh reading every collection (up to
	// every 2s live) re-scans /proc/mounts and statfs-es every disk for
	// nothing. Reuse the last completed reading for a short window.
	if c.lastDisks != nil && time.Since(c.lastDisksAt) < diskCacheTTL {
		return c.lastDisks
	}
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
		c.lastDisksAt = time.Now()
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
