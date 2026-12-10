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

// checkLine builds one self-test line with the fields every check sets.
// Checks that adjust a line afterwards (agent address) still mutate it.
func checkLine(key, title, status, summary, detail string) selfTestLine {
	return selfTestLine{Key: key, Title: title, Status: status, Summary: summary, Detail: detail}
}

func (d *dashboardHandlers) selfTestDatabase(ctx context.Context, add func(selfTestLine)) {
	db := d.db.DB()
	var quick string
	quickErr := db.QueryRowContext(ctx, "PRAGMA quick_check").Scan(&quick)
	var version int
	versionErr := db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version)

	switch {
	case quickErr != nil:
		add(checkLine("database", "Database", diagCritical, "The master database could not be checked.", quickErr.Error()))
	case quick != "ok":
		add(checkLine("database", "Database", diagCritical, "SQLite reported a damaged database.", quick))
	case versionErr != nil:
		add(checkLine("database", "Database", diagWarning, "The migration version could not be read.", versionErr.Error()))
	case version < database.LatestVersion():
		add(checkLine("database", "Database", diagCritical, "The database schema is behind the master.", fmt.Sprintf("schema version %d, master expects %d", version, database.LatestVersion())))
	case version > database.LatestVersion():
		add(checkLine("database", "Database", diagWarning, "The database schema is newer than this master.", fmt.Sprintf("schema version %d, this master expects %d; run an older master or migrate forward", version, database.LatestVersion())))
	default:
		add(checkLine("database", "Database", diagOK, "The database passed quick_check and is on the latest schema.", ""))
	}

	path := d.masterDBPath
	dbFile, dbErr := os.Stat(path)
	walFile, walErr := os.Stat(path + "-wal")
	if dbErr != nil && walErr != nil {
		add(checkLine("size", "Database size", diagSkipped, "Database and WAL sizes are not available.", ""))
		return
	}
	size := fmt.Sprintf("database %s", mebibytes(dbFile, dbErr))
	if walErr == nil {
		size += fmt.Sprintf(", WAL %s", mebibytes(walFile, nil))
	}
	add(checkLine("size", "Database size", diagOK, size+".", ""))
}

func (d *dashboardHandlers) selfTestBackups(add func(selfTestLine)) {
	name, at, found := latestBackup(d.dataDir)
	if !found {
		add(checkLine("backups", "Backups", diagSkipped, "No backup snapshot has been created yet.", "Maintenance creates a snapshot in <data_dir>/backups shortly after startup and nightly thereafter."))
		return
	}
	if _, err := VerifyBackup(d.dataDir, name); err != nil {
		add(checkLine("backups", "Backups", diagWarning, "Latest backup is not restorable.", err.Error()))
		return
	}
	if !at.IsZero() && time.Since(at) > 36*time.Hour {
		add(checkLine("backups", "Backups", diagWarning, fmt.Sprintf("Latest backup %s is %s old.", name, time.Since(at).Round(time.Minute)), ""))
		return
	}
	add(checkLine("backups", "Backups", diagOK, fmt.Sprintf("Latest backup %s (%s ago).", name, time.Since(at).Round(time.Second)), ""))
}

// selfTestLog reports the real log store. Master and agent lines are readable
// through GET /api/logs; a missing logs.db means that path cannot work.
func (d *dashboardHandlers) selfTestLog(add func(selfTestLine)) {
	path := filepath.Join(d.dataDir, "logs.db")
	if d.logReady == nil || !d.logReady() {
		add(checkLine("log", "Log", diagWarning, "The log store could not be opened; only stdout logs are available.", path))
		return
	}
	if err := quickCheckDB(path); err != nil {
		add(checkLine("log", "Log", diagWarning, "The log store is not readable.", err.Error()))
		return
	}
	add(checkLine("log", "Log", diagOK, "Master and agent log lines are stored here and searchable from the Logs page.", path))
}

func (d *dashboardHandlers) selfTestDataDir(add func(selfTestLine)) {
	probe, err := os.CreateTemp(d.dataDir, "selftest-*")
	if err != nil {
		add(checkLine("data-dir", "Data directory", diagCritical, "The master cannot write to its data directory.", err.Error()))
		return
	}
	name := probe.Name()
	_, writeErr := probe.WriteString("ok")
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if writeErr != nil || closeErr != nil || removeErr != nil {
		detail := firstError(writeErr, closeErr, removeErr)
		add(checkLine("data-dir", "Data directory", diagCritical, "The master cannot write and delete a probe file in its data directory.", detail.Error()))
		return
	}
	add(checkLine("data-dir", "Data directory", diagOK, "The master can write and delete files in its data directory.", ""))
}

func (d *dashboardHandlers) selfTestJoinToken(add func(selfTestLine)) {
	path := filepath.Join(d.dataDir, "master-join-token")
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		add(checkLine("join-token", "Join token", diagCritical, "The master join token is missing.", "Agents cannot enroll until the master generates it on startup."))
	case err != nil:
		add(checkLine("join-token", "Join token", diagWarning, "The master join token could not be read.", err.Error()))
	case info.IsDir():
		add(checkLine("join-token", "Join token", diagCritical, "The join token path is a directory.", path))
	case info.Mode().Perm() != 0600:
		add(checkLine("join-token", "Join token", diagWarning, fmt.Sprintf("The join token mode is %04o, not 0600.", info.Mode().Perm()), path))
	default:
		add(checkLine("join-token", "Join token", diagOK, "The join token exists with mode 0600.", ""))
	}
}

func (d *dashboardHandlers) selfTestFreeSpace(add func(selfTestLine)) {
	var stat system.StatFS
	if err := system.Statfs(d.dataDir, &stat); err != nil {
		add(checkLine("free-space", "Free space", diagSkipped, "Free space on the data directory could not be read.", err.Error()))
		return
	}
	free := stat.Bfree * uint64(stat.Bsize)
	status := diagOK
	if free < selfTestLowFree {
		status = diagCritical
	} else if free < selfTestMinFree {
		status = diagWarning
	}
	add(checkLine("free-space", "Free space", status, fmt.Sprintf("The data directory has %s free.", mebibytesNumber(free)), ""))
}

func (d *dashboardHandlers) selfTestLocalAgent(add func(selfTestLine)) {
	devices, err := d.registry.List()
	if err != nil {
		add(checkLine("local-agent", "Master agent", diagWarning, "The device list could not be read.", err.Error()))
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
		add(checkLine("local-agent", "Master agent", diagCritical, "No master device has enrolled.", ""))
		return
	}
	if !d.agentService.Connected(masterID) {
		add(checkLine("local-agent", "Master agent", diagCritical, "The master's own agent has no live session.", "Every device session goes through the master agent; check the master log."))
		return
	}
	arch, hash, _ := d.agentService.Build(masterID)
	if arch == "" || hash == "" {
		add(checkLine("local-agent", "Master agent", diagWarning, "The local agent did not report its build.", ""))
		return
	}
	wantHash, hasBuild := d.dist.Hash(arch)
	if !hasBuild {
		add(checkLine("local-agent", "Master agent", diagWarning, fmt.Sprintf("The master has no agent build for linux/%s.", arch), ""))
		return
	}
	if hash != wantHash {
		add(checkLine("local-agent", "Master agent", diagWarning, "The local agent runs an older build than the master.", ""))
		return
	}
	add(checkLine("local-agent", "Master agent", diagOK, "The local agent is connected and runs the master's build.", ""))
}

// selfTestAgentAddress makes the relation between the address advertised to
// devices and the addresses actually bound visible in one line.
func (d *dashboardHandlers) selfTestAgentAddress(add func(selfTestLine)) {
	if d.agentURL == nil {
		return
	}
	url, err := d.agentURL()
	if err != nil {
		line := checkLine("agent-address", "Remote agent address", diagWarning, "No address is configured for remote agents.", err.Error()+" The deploy button refuses until this is set.")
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
	line := checkLine("agent-address", "Remote agent address", diagOK, fmt.Sprintf("Remote agents are told to dial %s.", url), "Bound on "+strings.Join(bound, ", ")+".")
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
		add(checkLine("builds", "Agent builds", diagWarning, "The master is missing agent builds: "+strings.Join(missing, ", ")+".", "Devices with those CPU architectures cannot be installed. Run 'make build' on the master."))
		return
	}
	add(checkLine("builds", "Agent builds", diagOK, "Agent builds for amd64, arm64 and 32-bit ARM are present.", ""))
}

func (d *dashboardHandlers) selfTestMaintenance(add func(selfTestLine)) {
	last, err := d.maintenance()
	switch {
	case last.IsZero():
		add(checkLine("maintenance", "Maintenance", diagSkipped, "The first maintenance run has not happened yet.", ""))
	case err != nil:
		add(checkLine("maintenance", "Maintenance", diagCritical, "The last maintenance run failed.", err.Error()))
	default:
		add(checkLine("maintenance", "Maintenance", diagOK, fmt.Sprintf("The last maintenance run succeeded %s ago.", time.Since(last).Round(time.Second)), ""))
	}
}
