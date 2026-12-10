package system

import (
	"bufio"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Service answers the agent's questions about its host: current stats and the
// process list.
type Service struct {
	collector *Collector

	procMu   sync.Mutex
	prevProc map[int]procSample
	// procCache memoises the last result per (limit, sortBy) for a moment:
	// the dashboard polls the process list while viewing a device, and a
	// rescan is a read of every /proc/<pid>/stat on the machine.
	procCache map[string]procCacheEntry
}

type procCacheEntry struct {
	at        time.Time
	processes []Process
}

const processCacheTTL = 750 * time.Millisecond

type procSample struct {
	ticks uint64
	at    time.Time
}

const clockTicks = 100 // Linux USER_HZ

var userCache sync.Map

// NewService creates a system service reading from collector.
func NewService(collector *Collector) *Service {
	return &Service{collector: collector}
}

// GetStats reads the host's current stats.
func (s *Service) GetStats() (*Stats, error) {
	return s.collector.Collect(), nil
}

// Process represents a running process.
type Process struct {
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	State   string  `json:"state"`
	User    string  `json:"user"`
	CPU     float64 `json:"cpu"`
	Memory  float64 `json:"memory"`
	VSZ     uint64  `json:"vsz"`
	RSS     uint64  `json:"rss"`
	Command string  `json:"command"`
}

// GetProcesses returns a list of running processes. sortBy may be "cpu"
// (default), "memory", or "pid".
//
// Everything needed to rank a process is in /proc/<pid>/stat, so that is the
// only file read for every process. The owner and command line cost two more
// reads each and are fetched only for the rows that are returned.
func (s *Service) GetProcesses(limit int, sortBy string) ([]Process, error) {
	s.procMu.Lock()
	defer s.procMu.Unlock()

	cacheKey := strconv.Itoa(limit) + "|" + sortBy
	if s.procCache != nil {
		if entry, ok := s.procCache[cacheKey]; ok && time.Since(entry.at) < processCacheTTL {
			return append([]Process(nil), entry.processes...), nil
		}
	}

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}

	now := time.Now()
	prev := s.prevProc
	next := make(map[int]procSample, len(entries))
	var processes []Process
	var totalMemory uint64
	if stats := s.collector.Latest(); stats != nil {
		totalMemory = stats.Memory.Total
	}
	pageSize := uint64(os.Getpagesize())
	maxCPU := float64(runtime.NumCPU() * 100)

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}

		statData, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		proc, ticks := parseProcStat(pid, string(statData), pageSize)
		if totalMemory > 0 {
			proc.Memory = float64(proc.RSS) / float64(totalMemory) * 100
		}

		if old, ok := prev[pid]; ok && now.After(old.at) && ticks >= old.ticks {
			elapsed := now.Sub(old.at).Seconds()
			if elapsed > 0 {
				proc.CPU = float64(ticks-old.ticks) / clockTicks / elapsed * 100
				if proc.CPU > maxCPU {
					proc.CPU = maxCPU
				}
			}
		}
		next[pid] = procSample{ticks: ticks, at: now}
		processes = append(processes, proc)
	}
	s.prevProc = next

	switch sortBy {
	case "memory", "rss", "mem":
		sort.Slice(processes, func(i, j int) bool { return processes[i].RSS > processes[j].RSS })
	case "pid":
		sort.Slice(processes, func(i, j int) bool { return processes[i].PID < processes[j].PID })
	default:
		sort.Slice(processes, func(i, j int) bool {
			if processes[i].CPU == processes[j].CPU {
				return processes[i].RSS > processes[j].RSS
			}
			return processes[i].CPU > processes[j].CPU
		})
	}

	if limit > 0 && len(processes) > limit {
		processes = processes[:limit]
	}
	for i := range processes {
		fillProcessDetails(&processes[i])
	}

	if s.procCache == nil {
		s.procCache = make(map[string]procCacheEntry)
	}
	s.procCache[cacheKey] = procCacheEntry{at: time.Now(), processes: append([]Process(nil), processes...)}

	return processes, nil
}

// parseProcStat reads the fields of /proc/<pid>/stat that rank a process:
// name, state, CPU ticks and memory. Field numbers below are the ones in
// proc(5); after "pid (comm) " is cut off, field N sits at index N-3.
func parseProcStat(pid int, stat string, pageSize uint64) (Process, uint64) {
	proc := Process{PID: pid}

	// The name is in parentheses and may itself contain spaces or brackets.
	start := strings.Index(stat, "(")
	end := strings.LastIndex(stat, ")")
	if start >= 0 && end > start {
		proc.Name = stat[start+1 : end]
		stat = stat[end+1:]
	}

	fields := strings.Fields(stat)
	if len(fields) > 0 {
		proc.State = fields[0]
	}

	var ticks uint64
	if len(fields) >= 13 {
		utime, _ := strconv.ParseUint(fields[11], 10, 64) // field 14
		stime, _ := strconv.ParseUint(fields[12], 10, 64) // field 15
		ticks = utime + stime
	}
	if len(fields) >= 22 {
		proc.VSZ, _ = strconv.ParseUint(fields[20], 10, 64)  // field 23, bytes
		rssPages, _ := strconv.ParseUint(fields[21], 10, 64) // field 24, pages
		proc.RSS = rssPages * pageSize
	}
	return proc, ticks
}

// fillProcessDetails adds the owner and command line. A process that exited
// since it was listed keeps its name as the command.
func fillProcessDetails(proc *Process) {
	procDir := filepath.Join("/proc", strconv.Itoa(proc.PID))

	if status, err := os.ReadFile(filepath.Join(procDir, "status")); err == nil {
		scanner := bufio.NewScanner(strings.NewReader(string(status)))
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "Uid:") {
				parts := strings.Fields(line)
				if len(parts) >= 2 {
					proc.User = resolveUser(parts[1])
				}
				break
			}
		}
	}

	if cmdData, err := os.ReadFile(filepath.Join(procDir, "cmdline")); err == nil {
		proc.Command = strings.TrimSpace(strings.ReplaceAll(string(cmdData), "\x00", " "))
	}
	if proc.Command == "" {
		proc.Command = "[" + proc.Name + "]"
	}
}
func resolveUser(uid string) string {
	if cached, ok := userCache.Load(uid); ok {
		return cached.(string)
	}
	name := uid
	if u, err := user.LookupId(uid); err == nil && u.Username != "" {
		name = u.Username
	}
	userCache.Store(uid, name)
	return name
}
