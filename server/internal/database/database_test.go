package database

import (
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

	if LatestVersion() != 2 {
		t.Fatalf("LatestVersion() = %d, want 2", LatestVersion())
	}
	var applied, count int
	if err := db.DB().QueryRow(`SELECT COALESCE(MAX(version), 0), (SELECT COUNT(*) FROM schema_migrations) FROM schema_migrations`).Scan(&applied, &count); err != nil {
		t.Fatal(err)
	}
	if applied != 2 || count != 2 {
		t.Fatalf("schema_migrations = version %d with %d rows, want version 2 with 2 rows", applied, count)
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
		"agent_job_logs", "agent_jobs", "check_results", "deployments",
		"device_actions", "devices", "metric_samples", "schema_migrations",
		"script_targets", "scripts", "tower_settings",
	}
	sort.Strings(want)
	if strings.Join(tables, ",") != strings.Join(want, ",") {
		t.Fatalf("tables = %v, want %v", tables, want)
	}

	columns := map[string][]string{
		"devices":        {"machine_id", "on_disconnect", "offline_since", "offline_reason", "deploy_id", "master"},
		"deployments":    {"connect_diag"},
		"agent_jobs":     {"last_seq", "log_bytes", "log_truncated", "script_id", "run_kind", "pid", "detached"},
		"agent_job_logs": {"start_offset", "end_offset"},
		"scripts":        {"timeout_sec", "confirm_before_run", "exclusive", "params_json"},
		"script_targets": {"command_override", "cwd_override"},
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
}
