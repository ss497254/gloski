package master

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/agentdist"
	"github.com/ss497254/gloski/internal/database"
	"github.com/ss497254/gloski/internal/errcode"
	"github.com/ss497254/gloski/internal/system"
)

func (d *dashboardHandlers) selfTestDatabase(ctx context.Context, add func(selfTestLine)) {
	db := d.db.DB()
	var quick string
	quickErr := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&quick)
	var version int
	versionErr := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version)

	switch {
	case quickErr != nil:
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagCritical,
			Summary: "The master database could not be checked.",
			Detail:  quickErr.Error(),
		})
	case quick != "ok":
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagCritical,
			Summary: "SQLite reported a damaged database.",
			Detail:  quick,
		})
	case versionErr != nil:
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagWarning,
			Summary: "The migration version could not be read.",
			Detail:  versionErr.Error(),
		})
	case version < database.LatestVersion():
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagCritical,
			Summary: "The database schema is behind the master.",
			Detail:  fmt.Sprintf("schema version %d, master expects %d", version, database.LatestVersion()),
		})
	case version > database.LatestVersion():
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagWarning,
			Summary: "The database schema is newer than this master.",
			Detail:  fmt.Sprintf("schema version %d, this master expects %d; run an older master or migrate forward", version, database.LatestVersion()),
		})
	default:
		add(selfTestLine{
			Key: "database", Title: "Database", Status: diagOK,
			Summary: "The database passed quick_check and is on the latest schema.",
		})
	}

	path := d.masterDBPath
	dbFile, dbErr := os.Stat(path)
	walFile, walErr := os.Stat(path + "-wal")
	if dbErr != nil && walErr != nil {
		add(selfTestLine{
			Key: "size", Title: "Database size", Status: diagSkipped,
			Summary: "Database and WAL sizes are not available.",
		})
		return
	}
	size := fmt.Sprintf("database %s", mebibytes(dbFile, dbErr))
	if walErr == nil {
		size += fmt.Sprintf(", WAL %s", mebibytes(walFile, nil))
	}
	add(selfTestLine{
		Key: "size", Title: "Database size", Status: diagOK, Summary: size + ".",
	})
}

func (d *dashboardHandlers) selfTestBackups(add func(selfTestLine)) {
	name, at, found := latestBackup(d.dataDir)
	if !found {
		add(selfTestLine{
			Key:     "backups",
			Title:   "Backups",
			Status:  diagSkipped,
			Summary: "No backup snapshot has been created yet.",
			Detail:  "Maintenance creates a snapshot in <data_dir>/backups shortly after startup and nightly thereafter.",
		})
		return
	}
	if _, err := VerifyBackup(d.dataDir, name); err != nil {
		add(selfTestLine{
			Key:     "backups",
			Title:   "Backups",
			Status:  diagWarning,
			Summary: "Latest backup is not restorable.",
			Detail:  err.Error(),
		})
		return
	}
	if !at.IsZero() && time.Since(at) > 36*time.Hour {
		add(selfTestLine{
			Key:     "backups",
			Title:   "Backups",
			Status:  diagWarning,
			Summary: fmt.Sprintf("Latest backup %s is %s old.", name, time.Since(at).Round(time.Minute)),
		})
		return
	}
	add(selfTestLine{
		Key:     "backups",
		Title:   "Backups",
		Status:  diagOK,
		Summary: fmt.Sprintf("Latest backup %s (%s ago).", name, time.Since(at).Round(time.Second)),
	})
}

// selfTestLog reports the real log store. Master and agent lines are readable
// through GET /api/logs; a missing logs.db means that path cannot work.
func (d *dashboardHandlers) selfTestLog(add func(selfTestLine)) {
	path := filepath.Join(d.dataDir, "logs.db")
	if d.logReady == nil || !d.logReady() {
		add(selfTestLine{
			Key: "log", Title: "Log", Status: diagWarning,
			Summary: "The log store could not be opened; only stdout logs are available.",
			Detail:  path,
		})
		return
	}
	if err := quickCheckDB(path); err != nil {
		add(selfTestLine{
			Key: "log", Title: "Log", Status: diagWarning,
			Summary: "The log store is not readable.",
			Detail:  err.Error(),
		})
		return
	}
	add(selfTestLine{
		Key:     "log",
		Title:   "Log",
		Status:  diagOK,
		Summary: "Master and agent log lines are stored here and searchable from the Logs page.",
		Detail:  path,
	})
}

func (d *dashboardHandlers) selfTestDataDir(add func(selfTestLine)) {
	probe, err := os.CreateTemp(d.dataDir, "selftest-*")
	if err != nil {
		add(selfTestLine{
			Key: "data-dir", Title: "Data directory", Status: diagCritical,
			Summary: "The master cannot write to its data directory.",
			Detail:  err.Error(),
		})
		return
	}
	name := probe.Name()
	_, writeErr := probe.WriteString("ok")
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if writeErr != nil || closeErr != nil || removeErr != nil {
		detail := firstError(writeErr, closeErr, removeErr)
		add(selfTestLine{
			Key: "data-dir", Title: "Data directory", Status: diagCritical,
			Summary: "The master cannot write and delete a probe file in its data directory.",
			Detail:  detail.Error(),
		})
		return
	}
	add(selfTestLine{
		Key: "data-dir", Title: "Data directory", Status: diagOK,
		Summary: "The master can write and delete files in its data directory.",
	})
}

func (d *dashboardHandlers) selfTestJoinToken(add func(selfTestLine)) {
	path := filepath.Join(d.dataDir, "master-join-token")
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		add(selfTestLine{
			Key: "join-token", Title: "Join token", Status: diagCritical,
			Summary: "The master join token is missing.",
			Detail:  "Agents cannot enroll until the master generates it on startup.",
		})
	case err != nil:
		add(selfTestLine{
			Key: "join-token", Title: "Join token", Status: diagWarning,
			Summary: "The master join token could not be read.",
			Detail:  err.Error(),
		})
	case info.IsDir():
		add(selfTestLine{
			Key: "join-token", Title: "Join token", Status: diagCritical,
			Summary: "The join token path is a directory.",
			Detail:  path,
		})
	case info.Mode().Perm() != 0600:
		add(selfTestLine{
			Key: "join-token", Title: "Join token", Status: diagWarning,
			Summary: fmt.Sprintf("The join token mode is %04o, not 0600.", info.Mode().Perm()),
			Detail:  path,
		})
	default:
		add(selfTestLine{
			Key: "join-token", Title: "Join token", Status: diagOK,
			Summary: "The join token exists with mode 0600.",
		})
	}
}

func (d *dashboardHandlers) selfTestFreeSpace(add func(selfTestLine)) {
	var stat system.StatFS
	if err := system.Statfs(d.dataDir, &stat); err != nil {
		add(selfTestLine{
			Key: "free-space", Title: "Free space", Status: diagSkipped,
			Summary: "Free space on the data directory could not be read.",
			Detail:  err.Error(),
		})
		return
	}
	free := stat.Bfree * uint64(stat.Bsize)
	status := diagOK
	if free < selfTestLowFree {
		status = diagCritical
	} else if free < selfTestMinFree {
		status = diagWarning
	}
	add(selfTestLine{
		Key: "free-space", Title: "Free space", Status: status,
		Summary: fmt.Sprintf("The data directory has %s free.", mebibytesNumber(free)),
	})
}

func (d *dashboardHandlers) selfTestLocalAgent(add func(selfTestLine)) {
	devices, err := d.fleetSvc.List()
	if err != nil {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagWarning,
			Summary: "The device list could not be read.",
			Detail:  err.Error(),
		})
		return
	}
	var masterID string
	for i := range devices {
		if devices[i].Master {
			masterID = devices[i].ID
			break
		}
	}
	if masterID == "" {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagCritical,
			Summary: "No master device has enrolled.",
		})
		return
	}
	if !d.agentService.Connected(masterID) {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagCritical,
			Summary: "The master's own agent has no live session.",
			Detail:  "Every device session goes through the master agent; check the master log.",
		})
		return
	}
	arch, hash, _ := d.agentService.Build(masterID)
	if arch == "" || hash == "" {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagWarning,
			Summary: "The local agent did not report its build.",
		})
		return
	}
	build := d.dist.Build(arch)
	if build == nil {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagWarning,
			Summary: fmt.Sprintf("The master has no agent build for linux/%s.", arch),
		})
		return
	}
	if hash != build.SHA256 {
		add(selfTestLine{
			Key: "local-agent", Title: "Master agent", Status: diagWarning,
			Summary: "The local agent runs an older build than the master.",
		})
		return
	}
	add(selfTestLine{
		Key: "local-agent", Title: "Master agent", Status: diagOK,
		Summary: "The local agent is connected and runs the master's build.",
	})
}

// selfTestAgentAddress makes the relation between the address advertised to
// devices and the addresses actually bound visible in one line.
func (d *dashboardHandlers) selfTestAgentAddress(add func(selfTestLine)) {
	if d.agentURL == nil {
		return
	}
	url, err := d.agentURL()
	if err != nil {
		line := selfTestLine{
			Key: "agent-address", Title: "Remote agent address", Status: diagWarning,
			Summary: "No address is configured for remote agents.",
			Detail:  err.Error() + " The deploy button refuses until this is set.",
		}
		// Without an explicit URL the address comes from Tailscale, so a
		// missing tailscale0 is the real cause.
		if d.agentOverride == nil || d.agentOverride() == "" {
			line.DependsOn = errcode.TailscaleDown
		}
		add(line)
		return
	}
	bound := []string{}
	if d.agentAddrs != nil {
		bound = d.agentAddrs()
	}
	line := selfTestLine{
		Key: "agent-address", Title: "Remote agent address", Status: diagOK,
		Summary: fmt.Sprintf("Remote agents are told to dial %s.", url),
		Detail:  "Bound on " + strings.Join(bound, ", ") + ".",
	}
	if len(bound) == 0 {
		line.Status = diagWarning
		line.Detail = "No local address could bind the agent port; remote devices cannot connect."
	}
	add(line)
}

func (d *dashboardHandlers) selfTestBuilds(add func(selfTestLine)) {
	available := make(map[string]bool)
	for _, arch := range d.dist.Builds() {
		available[arch] = true
	}
	missing := []string{}
	for _, arch := range agentdist.Arches {
		if !available[arch] {
			missing = append(missing, arch)
		}
	}
	if len(missing) > 0 {
		add(selfTestLine{
			Key: "builds", Title: "Agent builds", Status: diagWarning,
			Summary: "The master is missing agent builds: " + strings.Join(missing, ", ") + ".",
			Detail:  "Devices with those CPU architectures cannot be installed. Run 'make build' on the master.",
		})
		return
	}
	add(selfTestLine{
		Key: "builds", Title: "Agent builds", Status: diagOK,
		Summary: "Agent builds for amd64, arm64 and 32-bit ARM are present.",
	})
}

func (d *dashboardHandlers) selfTestMaintenance(add func(selfTestLine)) {
	last, err := d.maintenance()
	switch {
	case last.IsZero():
		add(selfTestLine{
			Key: "maintenance", Title: "Maintenance", Status: diagSkipped,
			Summary: "The first maintenance run has not happened yet.",
		})
	case err != nil:
		add(selfTestLine{
			Key: "maintenance", Title: "Maintenance", Status: diagCritical,
			Summary: "The last maintenance run failed.",
			Detail:  err.Error(),
		})
	default:
		add(selfTestLine{
			Key: "maintenance", Title: "Maintenance", Status: diagOK,
			Summary: fmt.Sprintf("The last maintenance run succeeded %s ago.", time.Since(last).Round(time.Second)),
		})
	}
}
