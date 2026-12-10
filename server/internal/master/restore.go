package master

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/ss497254/gloski/internal/logger"
	_ "modernc.org/sqlite"
)

// A backup is only as good as the restore that can use it. These helpers run
// from the CLI with the master stopped: a lock file keeps a running master
// from having its database swapped underneath it.
const masterLockName = "master.lock"

var errMasterRunning = errors.New("the master is running; stop it before restoring a backup")

type masterLock struct {
	file *os.File
}

// acquireMasterLock is held for the master's lifetime. Restore takes the same
// lock non-blocking, so it cannot race a live server.
func acquireMasterLock(dataDir string) (*masterLock, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("data directory is not configured")
	}
	path := filepath.Join(dataDir, masterLockName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, errMasterRunning
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &masterLock{file: file}, nil
}

func (l *masterLock) release() {
	if l == nil || l.file == nil {
		return
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}

// resolveBackupDir accepts either a snapshot name (relative to <data_dir>/
// backups) or an explicit path to a backup directory.
func resolveBackupDir(dataDir, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("no backup snapshot was named")
	}
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\`) {
		return filepath.Clean(name), nil
	}
	if name == "." || strings.Contains(name, "..") {
		return "", fmt.Errorf("invalid snapshot name %q", name)
	}
	return filepath.Join(dataDir, backupDirName, name), nil
}

// quickCheckDB opens a candidate read-only and verifies it. It never repairs
// or changes the file it checks.
// Successful quick_checks are cached briefly keyed by path+size+mtime: the
// walk reads every page, and the self-test polls it about once a minute
// against logs.db (which grows toward 500k rows). Failures are never cached,
// and a changed file (new size or mtime) misses the cache, so a repaired
// database is re-checked at once.
var quickCheckCache = struct {
	sync.Mutex
	ok map[string]time.Time
}{ok: make(map[string]time.Time)}

const quickCheckCacheTTL = 5 * time.Minute

func quickCheckDB(path string) error {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return fmt.Errorf("database file missing: %s", path)
	}
	if info.Size() == 0 {
		return fmt.Errorf("database file is empty: %s", path)
	}
	cacheKey := fmt.Sprintf("%s|%d|%d", path, info.Size(), info.ModTime().UnixNano())
	quickCheckCache.Lock()
	if at, hit := quickCheckCache.ok[cacheKey]; hit && time.Since(at) < quickCheckCacheTTL {
		quickCheckCache.Unlock()
		return nil
	}
	quickCheckCache.Unlock()
	dsn := fmt.Sprintf("file:%s?mode=ro&_pragma=query_only(1)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("open candidate database: %w", err)
	}
	defer db.Close()

	var result string
	if err := db.QueryRow(`PRAGMA quick_check`).Scan(&result); err != nil {
		return fmt.Errorf("quick_check: %w", err)
	}
	if result != "ok" {
		if len(result) > 200 {
			result = result[:200] + "…"
		}
		return fmt.Errorf("quick_check: %s", result)
	}
	quickCheckCache.Lock()
	quickCheckCache.ok[cacheKey] = time.Now()
	quickCheckCache.Unlock()
	return nil
}

// VerifyBackup checks that a snapshot has both files and a readable database.
// It returns the resolved directory so callers do not have to resolve twice.
func VerifyBackup(dataDir, name string) (string, error) {
	dir, err := resolveBackupDir(dataDir, name)
	if err != nil {
		return "", err
	}
	dbPath := filepath.Join(dir, "master.db")
	if info, err := os.Stat(dbPath); err != nil || info.IsDir() {
		return "", fmt.Errorf("backup is missing master.db: %s", dir)
	}
	if info, err := os.Stat(filepath.Join(dir, "master-join-token")); err != nil || info.IsDir() {
		return "", fmt.Errorf("backup is missing master-join-token: %s", dir)
	}
	if err := quickCheckDB(dbPath); err != nil {
		return "", fmt.Errorf("backup %s is not restorable: %w", dir, err)
	}
	return dir, nil
}

func copyRestoreFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// RestoreBackup replaces the live database and join token with a verified
// snapshot. The old files are kept in .pre-restore-* until the master has
// booted with the restored ones; any failure here puts them back.
func RestoreBackup(dataDir, name string) error {
	lock, err := acquireMasterLock(dataDir)
	if err != nil {
		return err
	}
	defer lock.release()

	source, err := VerifyBackup(dataDir, name)
	if err != nil {
		return err
	}

	stamp := time.Now().UTC().Format("20060102-150405.000000000")
	staging := filepath.Join(dataDir, ".restore-"+stamp)
	oldDir := filepath.Join(dataDir, ".pre-restore-"+stamp)
	// WAL mode leaves -wal/-shm beside the database after an unclean stop.
	// They belong to the old database and must move with it: if they stay,
	// SQLite replays them into the restored file and the old data comes back.
	liveFiles := map[string]string{
		"master.db":         filepath.Join(dataDir, "master.db"),
		"master-join-token": filepath.Join(dataDir, "master-join-token"),
		"master.db-wal":     filepath.Join(dataDir, "master.db-wal"),
		"master.db-shm":     filepath.Join(dataDir, "master.db-shm"),
	}
	if err := os.MkdirAll(staging, 0700); err != nil {
		return fmt.Errorf("create restore staging dir: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			// Put every previous file back, including WAL/SHM. The rename is
			// harmless when the file was never moved out in the first place.
			for name, live := range liveFiles {
				old := filepath.Join(oldDir, name)
				if _, err := os.Stat(old); err == nil {
					_ = os.Rename(old, live)
				}
			}
		}
		_ = os.RemoveAll(staging)
	}()

	stagedDB := filepath.Join(staging, "master.db")
	stagedToken := filepath.Join(staging, "master-join-token")
	if err := copyRestoreFile(filepath.Join(source, "master.db"), stagedDB); err != nil {
		return fmt.Errorf("stage database: %w", err)
	}
	if err := copyRestoreFile(filepath.Join(source, "master-join-token"), stagedToken); err != nil {
		return fmt.Errorf("stage join token: %w", err)
	}
	if err := quickCheckDB(stagedDB); err != nil {
		return fmt.Errorf("copied database failed verification: %w", err)
	}

	if err := os.MkdirAll(oldDir, 0700); err != nil {
		return fmt.Errorf("create previous-files dir: %w", err)
	}
	for name, live := range liveFiles {
		if _, err := os.Stat(live); err == nil {
			if err := os.Rename(live, filepath.Join(oldDir, name)); err != nil {
				return fmt.Errorf("set aside previous %s: %w", name, err)
			}
		}
	}
	if err := os.Rename(stagedDB, liveFiles["master.db"]); err != nil {
		return fmt.Errorf("install restored database: %w", err)
	}
	if err := os.Rename(stagedToken, liveFiles["master-join-token"]); err != nil {
		return fmt.Errorf("install restored join token: %w", err)
	}
	committed = true
	logger.Info("Restored master state from backup %s (previous files kept in %s)", source, oldDir)
	return nil
}

// cleanupRestoreArtifacts runs after a successful boot. Staging dirs are
// always removed; the previous database is removed only once the live one
// passes quick_check, so a failed boot leaves both available by hand.
func cleanupRestoreArtifacts(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		return
	}
	liveOK := quickCheckDB(filepath.Join(dataDir, "master.db")) == nil
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".restore-") {
			_ = os.RemoveAll(filepath.Join(dataDir, name))
			continue
		}
		if strings.HasPrefix(name, ".pre-restore-") {
			if liveOK {
				_ = os.RemoveAll(filepath.Join(dataDir, name))
			} else {
				logger.Warn("Keeping previous database in %s because the live database failed quick_check", name)
			}
		}
	}
}
