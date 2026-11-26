package database

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// The DSN must actually apply its pragmas on every pooled connection.
func TestOpenAppliesPragmas(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "dir with space", "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var journal string
	var busy, foreignKeys int
	if err := db.DB().QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := db.DB().QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	if err := db.DB().QueryRow("PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if journal != "wal" || busy != 5000 || foreignKeys != 1 {
		t.Fatalf("journal_mode=%s busy_timeout=%d foreign_keys=%d", journal, busy, foreignKeys)
	}
}

func TestAgentJobsMigrationUpgradesLegacyTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()

	if _, err := raw.Exec(`
		CREATE TABLE agent_jobs (
			id TEXT PRIMARY KEY, device_id TEXT NOT NULL, command TEXT NOT NULL,
			cwd TEXT, status TEXT NOT NULL, exit_code INTEGER DEFAULT 0,
			error TEXT, created_at DATETIME NOT NULL, started_at DATETIME,
			finished_at DATETIME
		);
		CREATE TABLE agent_job_logs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, job_id TEXT NOT NULL,
			chunk BLOB NOT NULL, stderr INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL
		);
		INSERT INTO agent_jobs (id, device_id, command, status, created_at)
			VALUES ('job', 'device', 'true', 'finished', CURRENT_TIMESTAMP);
		INSERT INTO agent_job_logs (job_id, chunk, stderr, created_at)
			VALUES ('job', X'616263', 0, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatal(err)
	}

	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateAgentJobs(tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var bytes int
	if err := raw.QueryRow(`SELECT log_bytes FROM agent_jobs WHERE id = 'job'`).Scan(&bytes); err != nil {
		t.Fatal(err)
	}
	if bytes != 3 {
		t.Errorf("migrated log_bytes = %d, want 3", bytes)
	}
	for _, column := range []string{"last_seq", "log_bytes", "log_truncated"} {
		var found int
		if err := raw.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('agent_jobs') WHERE name = ?`, column).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if found != 1 {
			t.Errorf("migration did not add %s", column)
		}
	}
}

func TestOpenDropsLegacyStandaloneTables(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, table := range []string{"downloads", "download_share_links", "jobs", "pinned_folders"} {
		var found int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if found != 0 {
			t.Errorf("legacy table %s still exists after migration", table)
		}
	}
}

func TestMigration15BackfillsLogOffsetsAndTargetOverrides(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v14.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	// Run migrations 1..14 manually, seed legacy rows, then run migration 15 via Open().
	tx, err := raw.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, applied_at DATETIME DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations {
		if m.version == 15 {
			break
		}
		if m.apply != nil {
			if err := m.apply(tx); err != nil {
				t.Fatal(err)
			}
		} else if m.sql != "" {
			if _, err := tx.Exec(m.sql); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version) VALUES (?)`, m.version); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`
		INSERT INTO agent_jobs (id, device_id, command, status, created_at)
			VALUES ('j1', 'd1', 'echo hi', 'finished', CURRENT_TIMESTAMP),
			       ('j2', 'd1', 'echo ok', 'finished', CURRENT_TIMESTAMP);
		INSERT INTO agent_job_logs (job_id, chunk, stderr, created_at)
			VALUES ('j1', X'616263', 0, CURRENT_TIMESTAMP),
			       ('j1', X'6465', 0, CURRENT_TIMESTAMP),
			       ('j2', X'78797a', 0, CURRENT_TIMESTAMP);
	`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = raw.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	rows, err := db.DB().Query(`SELECT job_id, start_offset, end_offset FROM agent_job_logs ORDER BY id ASC`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type span struct {
		job        string
		start, end int64
	}
	var got []span
	for rows.Next() {
		var s span
		if err := rows.Scan(&s.job, &s.start, &s.end); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	want := []span{{"j1", 0, 3}, {"j1", 3, 5}, {"j2", 0, 3}}
	if len(got) != len(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("span[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}

	for _, col := range []string{"command_override", "cwd_override"} {
		var found int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('script_targets') WHERE name = ?`, col).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if found != 1 {
			t.Errorf("migration 15 did not add %s to script_targets", col)
		}
	}
}
