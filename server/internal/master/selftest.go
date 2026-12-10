package master

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/httpapi"
)

// selfTestLine is one read-only observation about the master itself, or, on
// /health, about the master's SSH access to one device. A skip is a check that
// cannot apply yet, never a failure.
//
// Borrowed from Tailscale's health "Warnable": Code is a stable name for the
// problem this check reports (from internal/errcode), Severity is how bad it
// is when it fails, and DependsOn names the code of the check it relies on.
// When that parent fails, HiddenBy is set to the failing root's code and the
// line does not count towards the verdict: the parent already explains it.
type selfTestLine struct {
	Key       string        `json:"key"`
	Section   string        `json:"section"`
	Title     string        `json:"title"`
	Status    string        `json:"status"`
	Summary   string        `json:"summary"`
	Detail    string        `json:"detail,omitempty"`
	Advice    string        `json:"advice,omitempty"`
	Code      string        `json:"code,omitempty"`
	Action    *healthAction `json:"action,omitempty"`
	Severity  string        `json:"severity,omitempty"`
	DependsOn string        `json:"depends_on,omitempty"`
	HiddenBy  string        `json:"hidden_by,omitempty"`
}

// The report is grouped so a wall of lines reads as a few short sections.
// Keys map to sections in one place; new lines get a sensible default.
const (
	sectionData    = "Data & storage"
	sectionAgents  = "Agents & builds"
	sectionNetwork = "Network & SSH"
	sectionOther   = "Other"
)

func selfTestSection(key string) string {
	switch key {
	case "database", "size", "data-dir", "free-space", "backups", "maintenance":
		return sectionData
	case "join-token", "local-agent", "builds":
		return sectionAgents
	case "tailscale", "tailscale-api", "tailscale-dns", "agent-address", "agent-url-local", "ssh-key":
		return sectionNetwork
	default:
		return sectionOther
	}
}

type selfTestResult struct {
	Status      string         `json:"status"`
	Lines       []selfTestLine `json:"lines"`
	GeneratedAt time.Time      `json:"generated_at"`
}

type runtimeSample struct {
	At         time.Time
	Goroutines int
	HeapMiB    uint64
}

const (
	selfTestMinFree   = 512 << 20 // below this, warn about the data directory
	selfTestLowFree   = 100 << 20 // below this, call it critical
	selfTestTrendSize = 3
)

func (d *dashboardHandlers) handleSelfTest(w http.ResponseWriter, r *http.Request) {
	httpapi.SuccessWithMessage(w, d.selfTest(r.Context()))
}

// selfTest walks the master's own health. It never changes configuration and
// the only write is a probe file that is deleted in the same call. The
// expensive per-database quick_checks inside it are cached (see
// quickCheckDB); the report itself is rebuilt every call so settings changes
// show up immediately.
func (d *dashboardHandlers) selfTest(ctx context.Context) selfTestResult {
	result := selfTestResult{Lines: []selfTestLine{}, GeneratedAt: time.Now().UTC()}
	add := func(line selfTestLine) {
		line.Section = selfTestSection(line.Key)
		result.Lines = append(result.Lines, withSelfTestMeta(line))
	}

	d.selfTestDatabase(ctx, add)
	d.selfTestDataDir(add)
	d.selfTestJoinToken(add)
	d.selfTestFreeSpace(add)
	d.selfTestBackups(add)
	d.selfTestLocalAgent(add)
	d.selfTestTailscale(ctx, add)
	d.selfTestAgentAddress(add)
	d.selfTestAgentURLLocal(ctx, add)
	d.selfTestSSHKey(add)
	d.selfTestBuilds(add)
	d.selfTestLog(add)
	d.selfTestMaintenance(add)
	d.selfTestRuntime(add)

	applyDependencies(result.Lines)
	result.Status = selfTestStatus(result.Lines)
	return result
}

// selfTestStatus folds the lines into one verdict. Skipped lines and lines
// hidden by a failed parent never count; a single critical beats any number
// of warnings.
func selfTestStatus(lines []selfTestLine) string {
	status := diagOK
	for _, line := range lines {
		if line.HiddenBy != "" {
			continue
		}
		if line.Status == diagCritical {
			return diagCritical
		}
		if line.Status == diagWarning {
			status = diagWarning
		}
	}
	return status
}

func (d *dashboardHandlers) selfTestRuntime(add func(selfTestLine)) {
	sample := runtimeSample{At: time.Now().UTC(), Goroutines: runtime.NumGoroutine()}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	sample.HeapMiB = mem.HeapAlloc >> 20

	d.samplesMu.Lock()
	d.runtimeSamples = append(d.runtimeSamples, sample)
	if len(d.runtimeSamples) > selfTestTrendSize {
		d.runtimeSamples = append([]runtimeSample{}, d.runtimeSamples[len(d.runtimeSamples)-selfTestTrendSize:]...)
	}
	samples := append([]runtimeSample{}, d.runtimeSamples...)
	d.samplesMu.Unlock()

	detail := make([]string, 0, len(samples))
	for _, point := range samples {
		detail = append(detail, fmt.Sprintf("%s: %d goroutines, %d MiB heap", point.At.Format(time.RFC3339), point.Goroutines, point.HeapMiB))
	}
	detail = append(detail, trend(samples))
	add(selfTestLine{
		Key: "runtime", Title: "Runtime", Status: diagOK,
		Summary: fmt.Sprintf("%d goroutines, %d MiB heap.", sample.Goroutines, sample.HeapMiB),
		Detail:  strings.Join(detail, "\n"),
	})
}

func (t *Tower) selfTest(ctx context.Context) selfTestResult {
	return t.dashboardAPI.selfTest(ctx)
}

// trend needs three points before it says anything, so one stray spike does
// not look like a problem.
func trend(samples []runtimeSample) string {
	if len(samples) < selfTestTrendSize {
		return fmt.Sprintf("Trend: need %d runs, have %d.", selfTestTrendSize, len(samples))
	}
	first, last := samples[0], samples[len(samples)-1]
	switch {
	case last.Goroutines > first.Goroutines && last.HeapMiB > first.HeapMiB:
		return "Trend: goroutines and heap are rising across the last three runs."
	case last.Goroutines < first.Goroutines && last.HeapMiB < first.HeapMiB:
		return "Trend: goroutines and heap are falling across the last three runs."
	default:
		return "Trend: no combined rise or fall across the last three runs."
	}
}

func mebibytes(info os.FileInfo, err error) string {
	if err != nil {
		return "unavailable"
	}
	return mebibytesNumber(uint64(info.Size()))
}

func mebibytesNumber(bytes uint64) string {
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
