package master

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ss497254/gloski/internal/logger"
)

const (
	backupDirName    = "backups"
	maxBackupsKept   = 7
	backupTimeFormat = "2006-01-02-150405"
)

// backupMaster snapshots the master SQLite database (via VACUUM INTO so WAL
// transactions are consistent) and master-join-token into <data_dir>/backups/.
// At most maxBackupsKept backup snapshots are retained.
func (t *Tower) backupMaster() error {
	if t.cfg == nil || strings.TrimSpace(t.cfg.DataDir) == "" {
		return nil
	}

	root := filepath.Join(t.cfg.DataDir, backupDirName)
	if err := os.MkdirAll(root, 0700); err != nil {
		return fmt.Errorf("create backup dir: %w", err)
	}

	stamp := time.Now().UTC().Format(backupTimeFormat)
	targetDir := filepath.Join(root, stamp)
	tmpDir := filepath.Join(root, ".tmp-"+stamp)
	_ = os.RemoveAll(tmpDir)
	if err := os.MkdirAll(tmpDir, 0700); err != nil {
		return fmt.Errorf("create temp backup dir: %w", err)
	}
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	dbDest := filepath.Join(tmpDir, "master.db")
	escaped := strings.ReplaceAll(dbDest, "'", "''")
	if _, err := t.db.DB().Exec(`VACUUM INTO '` + escaped + `'`); err != nil {
		return fmt.Errorf("vacuum database into backup: %w", err)
	}
	// The copy is complete; truncate the live WAL so it does not keep growing
	// after every nightly snapshot.
	if _, err := t.db.DB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return fmt.Errorf("checkpoint database after backup: %w", err)
	}

	tokenSrc := filepath.Join(t.cfg.DataDir, "master-join-token")
	if tokenData, err := os.ReadFile(tokenSrc); err == nil {
		if err := os.WriteFile(filepath.Join(tmpDir, "master-join-token"), tokenData, 0600); err != nil {
			return fmt.Errorf("copy join token into backup: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("read join token: %w", err)
	}

	_ = os.RemoveAll(targetDir)
	if err := os.Rename(tmpDir, targetDir); err != nil {
		return fmt.Errorf("finalize backup dir: %w", err)
	}
	cleanupTmp = false

	if err := pruneOldBackups(root, maxBackupsKept); err != nil {
		logger.Warn("Failed to prune old backups: %v", err)
	}
	return nil
}

func pruneOldBackups(root string, keep int) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var dirs []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".tmp-") {
			_ = os.RemoveAll(filepath.Join(root, name))
			continue
		}
		if !entry.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		dirs = append(dirs, name)
	}
	if len(dirs) <= keep {
		return nil
	}
	sort.Strings(dirs)
	for _, old := range dirs[:len(dirs)-keep] {
		if err := os.RemoveAll(filepath.Join(root, old)); err != nil {
			return err
		}
	}
	return nil
}

// latestBackup returns the newest backup directory name and timestamp, if any.
func latestBackup(dataDir string) (string, time.Time, bool) {
	if strings.TrimSpace(dataDir) == "" {
		return "", time.Time{}, false
	}
	root := filepath.Join(dataDir, backupDirName)
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", time.Time{}, false
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			dirs = append(dirs, entry.Name())
		}
	}
	if len(dirs) == 0 {
		return "", time.Time{}, false
	}
	sort.Strings(dirs)
	newest := dirs[len(dirs)-1]
	parsed, err := time.Parse(backupTimeFormat, newest)
	if err != nil {
		if info, statErr := os.Stat(filepath.Join(root, newest)); statErr == nil {
			return newest, info.ModTime().UTC(), true
		}
		return newest, time.Time{}, true
	}
	return newest, parsed.UTC(), true
}
