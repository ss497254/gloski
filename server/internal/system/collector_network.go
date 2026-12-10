package system

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Network totals and per-interface rates from /proc/net/dev.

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

		// Link state, cached: operstate changes rarely, but the file is one
		// open per interface per collection (dozens on container hosts).
		up := false
		if c.ifaceUp == nil {
			c.ifaceUp = make(map[string]ifaceUpState)
		}
		if cached, ok := c.ifaceUp[name]; ok && time.Since(cached.at) < time.Minute {
			up = cached.up
		} else {
			if flagsData, err := os.ReadFile(fmt.Sprintf("/sys/class/net/%s/operstate", name)); err == nil {
				up = strings.TrimSpace(string(flagsData)) == "up"
			}
			c.ifaceUp[name] = ifaceUpState{up: up, at: time.Now()}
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
