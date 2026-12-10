package database

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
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

func TestBaselineMigrationCreatesCurrentSchema(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "master.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if LatestVersion() != 7 {
		t.Fatalf("LatestVersion() = %d, want 7", LatestVersion())
	}
	var applied, count int
	if err := db.DB().QueryRow(`SELECT COALESCE(MAX(version), 0), (SELECT COUNT(*) FROM schema_migrations) FROM schema_migrations`).Scan(&applied, &count); err != nil {
		t.Fatal(err)
	}
	if applied != 7 || count != 7 {
		t.Fatalf("schema_migrations = version %d with %d rows, want version 7 with 7 rows", applied, count)
	}

	rows, err := db.DB().Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	sort.Strings(tables)

	want := []string{
		"agent_jobs", "deployments",
		"device_actions", "devices", "schema_migrations",
		"script_targets", "scripts", "tower_settings",
	}
	sort.Strings(want)
	if strings.Join(tables, ",") != strings.Join(want, ",") {
		t.Fatalf("tables = %v, want %v", tables, want)
	}

	columns := map[string][]string{
		"devices":        {"machine_id", "offline_since", "offline_reason", "deploy_id", "master"},
		"deployments":    {"connect_diag"},
		"agent_jobs":     {"last_seq", "log_bytes", "log_truncated", "script_id", "run_kind", "pid"},
		"scripts":        {"timeout_sec", "confirm_before_run", "exclusive", "params_json", "healthcheck_command", "healthcheck_interval_sec", "healthcheck_failures"},
		"script_targets": {"command_override", "cwd_override", "last_health_at", "health_failures", "health_error"},
	}
	for table, names := range columns {
		for _, name := range names {
			var found int
			err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, name).Scan(&found)
			if err != nil {
				t.Fatal(err)
			}
			if found != 1 {
				t.Errorf("%s is missing column %s.%s", table, table, name)
			}
		}
	}

	// Dropped by migration 4 along with detached services and the disconnect
	// policy.
	for table, names := range map[string][]string{
		"devices":    {"on_disconnect", "disconnect_grace_sec"},
		"scripts":    {"kill_on_agent_exit", "on_disconnect"},
		"agent_jobs": {"detached"},
	} {
		for _, name := range names {
			var found int
			if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, name).Scan(&found); err != nil {
				t.Fatal(err)
			}
			if found != 0 {
				t.Errorf("column %s.%s should have been dropped", table, name)
			}
		}
	}
}

// Migration 3 drops the tables that held fast-changing data and gives the
// space back, which deleting rows alone would not.
func TestSlimMigrationDropsTablesAndShrinksFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Rebuild what a version 2 database looked like, with bulky job output.
	for _, statement := range []string{
		`CREATE TABLE agent_job_logs (id INTEGER PRIMARY KEY AUTOINCREMENT, job_id TEXT NOT NULL, chunk BLOB NOT NULL)`,
		`CREATE TABLE metric_samples (device_id TEXT NOT NULL, metric TEXT NOT NULL, value REAL NOT NULL)`,
		`CREATE TABLE check_results (id INTEGER PRIMARY KEY AUTOINCREMENT, device_id TEXT NOT NULL)`,
		`ALTER TABLE devices ADD COLUMN stats_json TEXT`,
		`INSERT INTO devices (id, name, url, token, stats_json, created_at, updated_at)
			VALUES ('dev', 'dev', '', 'token', '{"hostname":"old"}', datetime('now'), datetime('now'))`,
		`ALTER TABLE devices ADD COLUMN on_disconnect TEXT NOT NULL DEFAULT 'keep_running'`,
		`ALTER TABLE devices ADD COLUMN disconnect_grace_sec INTEGER NOT NULL DEFAULT 60`,
		`ALTER TABLE scripts ADD COLUMN kill_on_agent_exit INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE scripts ADD COLUMN on_disconnect TEXT NOT NULL DEFAULT 'inherit'`,
		`ALTER TABLE agent_jobs ADD COLUMN detached INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_command`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_interval_sec`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_failures`,
		`ALTER TABLE script_targets DROP COLUMN last_health_at`,
		`ALTER TABLE script_targets DROP COLUMN health_failures`,
		`ALTER TABLE script_targets DROP COLUMN health_error`,
		`ALTER TABLE script_targets DROP COLUMN last_job_id`,
		`DELETE FROM schema_migrations WHERE version >= 3`,
	} {
		if _, err := db.DB().Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	chunk := make([]byte, 64<<10)
	for i := 0; i < 64; i++ {
		if _, err := db.DB().Exec(`INSERT INTO agent_job_logs (job_id, chunk) VALUES ('job', ?)`, chunk); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopening a version 2 database: %v", err)
	}
	defer db.Close()
	for _, table := range []string{"agent_job_logs", "metric_samples", "check_results"} {
		var found int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = ?`, table).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if found != 0 {
			t.Errorf("table %s survived the migration", table)
		}
	}
	var column, devices int
	if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('devices') WHERE name = 'stats_json'`).Scan(&column); err != nil {
		t.Fatal(err)
	}
	if err := db.DB().QueryRow(`SELECT COUNT(*) FROM devices WHERE id = 'dev'`).Scan(&devices); err != nil {
		t.Fatal(err)
	}
	if column != 0 || devices != 1 {
		t.Errorf("stats_json columns = %d, devices kept = %d; want 0 and 1", column, devices)
	}
	if _, err := db.DB().Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() >= before.Size()/4 {
		t.Errorf("database file is %d bytes after the migration, was %d; VACUUM did not reclaim the space", after.Size(), before.Size())
	}
}

// Migration 4 drops the disconnect policy and detached columns from a version 3
// database and keeps its rows.
func TestDropDisconnectPolicyMigrationKeepsRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "master.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`ALTER TABLE devices ADD COLUMN on_disconnect TEXT NOT NULL DEFAULT 'keep_running'`,
		`ALTER TABLE devices ADD COLUMN disconnect_grace_sec INTEGER NOT NULL DEFAULT 60`,
		`ALTER TABLE scripts ADD COLUMN kill_on_agent_exit INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE scripts ADD COLUMN on_disconnect TEXT NOT NULL DEFAULT 'inherit'`,
		`ALTER TABLE agent_jobs ADD COLUMN detached INTEGER NOT NULL DEFAULT 0`,
		`INSERT INTO devices (id, name, url, token, on_disconnect, created_at, updated_at)
			VALUES ('dev', 'dev', '', 'token', 'stop_after_grace', datetime('now'), datetime('now'))`,
		`INSERT INTO scripts (id, name, kind, command, kill_on_agent_exit, created_at, updated_at)
			VALUES ('sc', 'web', 'service', 'sleep 1', 1, datetime('now'), datetime('now'))`,
		`INSERT INTO agent_jobs (id, device_id, command, status, detached, created_at)
			VALUES ('job', 'dev', 'sleep 1', 'running', 1, datetime('now'))`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_command`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_interval_sec`,
		`ALTER TABLE scripts DROP COLUMN healthcheck_failures`,
		`ALTER TABLE script_targets DROP COLUMN last_health_at`,
		`ALTER TABLE script_targets DROP COLUMN health_failures`,
		`ALTER TABLE script_targets DROP COLUMN health_error`,
		`ALTER TABLE script_targets DROP COLUMN last_job_id`,
		`DELETE FROM schema_migrations WHERE version IN (4, 5, 6, 7)`,
	} {
		if _, err := db.DB().Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = Open(path)
	if err != nil {
		t.Fatalf("reopening a version 3 database: %v", err)
	}
	defer db.Close()
	for table, column := range map[string]string{
		"devices": "on_disconnect", "scripts": "kill_on_agent_exit", "agent_jobs": "detached",
	} {
		var found, rows int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		if found != 0 || rows != 1 {
			t.Errorf("%s: %s columns = %d, rows = %d; want 0 and 1", table, column, found, rows)
		}
	}
	// Migration 5 (service healthcheck) runs on the way up too.
	for table, column := range map[string]string{
		"scripts": "healthcheck_command", "script_targets": "health_error",
	} {
		var found int
		if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('`+table+`') WHERE name = ?`, column).Scan(&found); err != nil {
			t.Fatal(err)
		}
		if found != 1 {
			t.Errorf("%s: %s columns = %d, want 1 after migration 5", table, column, found)
		}
	}
	// Migration 7 (target last job) runs on the way up too.
	var found int
	if err := db.DB().QueryRow(`SELECT COUNT(*) FROM pragma_table_info('script_targets') WHERE name = 'last_job_id'`).Scan(&found); err != nil {
		t.Fatal(err)
	}
	if found != 1 {
		t.Errorf("script_targets last_job_id columns = %d, want 1 after migration 7", found)
	}
}
