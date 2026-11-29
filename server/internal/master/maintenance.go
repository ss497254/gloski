package master

import (
	"errors"
	"fmt"
	"time"

	"github.com/ss497254/gloski/internal/checks"
	"github.com/ss497254/gloski/internal/jobs"
	"github.com/ss497254/gloski/internal/logger"
)

const (
	maintenanceDelay = time.Minute
	maintenanceEvery = 24 * time.Hour
)

// maintenanceLoop keeps the master's database small. It runs shortly after
// start, so a master that is restarted often still cleans up, then daily.
func (t *Tower) maintenanceLoop() {
	timer := time.NewTimer(maintenanceDelay)
	defer timer.Stop()
	for {
		select {
		case <-t.stop:
			return
		case <-timer.C:
			t.pruneJobs()
			timer.Reset(maintenanceEvery)
		}
	}
}

// pruneJobs removes finished jobs past the retention window, thins check
// history and metric samples. The result is recorded for the self-test, which
// must not repeat the work or report a guess about the last run.
func (t *Tower) pruneJobs() {
	t.maintenanceRunMu.Lock()
	defer t.maintenanceRunMu.Unlock()

	err := func() error {
		// Every step runs even if an earlier one failed. In particular a prune
		// failure must not skip the nightly backup.
		var failures []error

		removed, pruneErr := t.agentService.PruneJobs(jobs.JobRetention)
		if pruneErr != nil {
			failures = append(failures, fmt.Errorf("prune jobs: %w", pruneErr))
		} else if removed > 0 {
			logger.Info("Deleted %d jobs finished more than %s ago", removed, jobs.JobRetention)
		}
		pruned, checkErr := t.checkStore.Prune(t.ctx, checks.HistoryLimit)
		if checkErr != nil {
			failures = append(failures, fmt.Errorf("prune check results: %w", checkErr))
		} else if pruned > 0 {
			logger.Info("Deleted %d old check results", pruned)
		}
		thinned, thinErr := t.metricStore.Thin(t.ctx, time.Now())
		if thinErr != nil {
			failures = append(failures, fmt.Errorf("thin metric samples: %w", thinErr))
		} else if thinned > 0 {
			logger.Info("Deleted %d old metric samples", thinned)
		}
		// Refresh query plans after the prune pass deleted many rows.
		if _, optimizeErr := t.db.DB().Exec(`PRAGMA optimize`); optimizeErr != nil {
			failures = append(failures, fmt.Errorf("optimize database: %w", optimizeErr))
		}
		if backupErr := t.backupMaster(); backupErr != nil {
			failures = append(failures, fmt.Errorf("backup master: %w", backupErr))
		}
		return errors.Join(failures...)
	}()

	t.maintenanceMu.Lock()
	t.lastMaintenance = time.Now().UTC()
	t.lastMaintenanceErr = err
	t.maintenanceMu.Unlock()

	if err != nil {
		logger.Warn("Maintenance failed: %v", err)
	}
}

func (t *Tower) maintenanceState() (time.Time, error) {
	t.maintenanceMu.Lock()
	defer t.maintenanceMu.Unlock()
	return t.lastMaintenance, t.lastMaintenanceErr
}
