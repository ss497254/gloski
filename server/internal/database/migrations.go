package database

import (
	"database/sql"
	"fmt"
)

// migrate runs pending schema migrations.
func (d *Database) migrate() error {
	_, err := d.db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)
	`)
	if err != nil {
		return fmt.Errorf("failed to create migrations table: %w", err)
	}

	var currentVersion int
	row := d.db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations")
	if err := row.Scan(&currentVersion); err != nil {
		return fmt.Errorf("failed to get current schema version: %w", err)
	}

	for _, m := range migrations {
		if m.version > currentVersion {
			if err := d.runMigration(m); err != nil {
				return fmt.Errorf("migration %d failed: %w", m.version, err)
			}
		}
	}
	return nil
}

// LatestVersion is the highest migration the master knows about.
func LatestVersion() int {
	if len(migrations) == 0 {
		return 0
	}
	return migrations[len(migrations)-1].version
}

type migration struct {
	version int
	name    string
	sql     string
	apply   func(*sql.Tx) error
}

func (d *Database) runMigration(m migration) error {
	tx, err := d.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if m.apply != nil {
		if err := m.apply(tx); err != nil {
			return fmt.Errorf("failed to apply migration: %w", err)
		}
	} else if _, err := tx.Exec(m.sql); err != nil {
		return fmt.Errorf("failed to execute migration SQL: %w", err)
	}

	if _, err := tx.Exec("INSERT INTO schema_migrations (version) VALUES (?)", m.version); err != nil {
		return fmt.Errorf("failed to record migration: %w", err)
	}
	return tx.Commit()
}

// migrations is the list of database migrations. Version 1 creates the whole
// current schema.
var migrations = []migration{
	{
		version: 1,
		name:    "initial_schema",
		sql:     initialSchema,
	},
	{
		version: 2,
		name:    "deployment_connect_diag",
		sql:     `ALTER TABLE deployments ADD COLUMN connect_diag TEXT NOT NULL DEFAULT ''`,
	},
}

const initialSchema = `
CREATE TABLE IF NOT EXISTS devices (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    url TEXT NOT NULL,
    token TEXT NOT NULL UNIQUE,
    hostname TEXT,
    platform TEXT,
    version TEXT,
    stats_json TEXT,
    created_at DATETIME NOT NULL,
    last_seen DATETIME,
    updated_at DATETIME NOT NULL,
    deploy_id TEXT,
    master INTEGER NOT NULL DEFAULT 0,
    machine_id TEXT,
    on_disconnect TEXT NOT NULL DEFAULT 'keep_running',
    disconnect_grace_sec INTEGER NOT NULL DEFAULT 60,
    offline_since DATETIME,
    offline_reason TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_devices_last_seen ON devices(last_seen);
CREATE INDEX IF NOT EXISTS idx_devices_token ON devices(token);
CREATE INDEX IF NOT EXISTS idx_devices_deploy_id ON devices(deploy_id);
CREATE INDEX IF NOT EXISTS idx_devices_master ON devices(master);

CREATE TABLE IF NOT EXISTS deployments (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    host TEXT NOT NULL,
    ssh_user TEXT,
    ssh_port INTEGER NOT NULL,
    agent_port INTEGER NOT NULL,
    master_url TEXT NOT NULL,
    status TEXT NOT NULL,
    remote_pid TEXT,
    device_id TEXT,
    error TEXT,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_deployments_status ON deployments(status);
CREATE INDEX IF NOT EXISTS idx_deployments_device_id ON deployments(device_id);

CREATE TABLE IF NOT EXISTS check_results (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    check_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    status TEXT NOT NULL,
    summary TEXT NOT NULL,
    details_json TEXT NOT NULL DEFAULT '[]',
    ran_at DATETIME NOT NULL,
    duration_ms INTEGER NOT NULL DEFAULT 0,
    interval_ns INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_check_results_latest ON check_results(check_id, device_id, ran_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS device_actions (
    id TEXT PRIMARY KEY,
    device_id TEXT NOT NULL,
    kind TEXT NOT NULL,
    target TEXT NOT NULL DEFAULT '',
    from_value TEXT NOT NULL DEFAULT '',
    to_value TEXT NOT NULL DEFAULT '',
    result TEXT NOT NULL,
    error TEXT NOT NULL DEFAULT '',
    undoable INTEGER NOT NULL DEFAULT 0,
    undone_at DATETIME,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_device_actions_recent ON device_actions(device_id, created_at DESC);

CREATE TABLE IF NOT EXISTS metric_samples (
    device_id TEXT NOT NULL,
    metric TEXT NOT NULL,
    ts DATETIME NOT NULL,
    day TEXT NOT NULL,
    value REAL NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_metric_samples_series ON metric_samples(device_id, metric, ts DESC);
-- The sample throttle looks up the newest ts for a device on every heartbeat,
-- without knowing the metric yet.
CREATE INDEX IF NOT EXISTS idx_metric_samples_latest ON metric_samples(device_id, ts DESC);

CREATE TABLE IF NOT EXISTS tower_settings (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS agent_jobs (
    id TEXT PRIMARY KEY,
    device_id TEXT NOT NULL,
    command TEXT NOT NULL,
    cwd TEXT,
    status TEXT NOT NULL,
    exit_code INTEGER DEFAULT 0,
    error TEXT,
    created_at DATETIME NOT NULL,
    started_at DATETIME,
    finished_at DATETIME,
    last_seq INTEGER NOT NULL DEFAULT 0,
    log_bytes INTEGER NOT NULL DEFAULT 0,
    log_truncated INTEGER NOT NULL DEFAULT 0,
    script_id TEXT NOT NULL DEFAULT '',
    run_kind TEXT NOT NULL DEFAULT 'adhoc',
    pid INTEGER NOT NULL DEFAULT 0,
    detached INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_agent_jobs_created ON agent_jobs(created_at);
CREATE INDEX IF NOT EXISTS idx_agent_jobs_device_status ON agent_jobs(device_id, status);
CREATE INDEX IF NOT EXISTS idx_agent_jobs_script ON agent_jobs(script_id, device_id);

CREATE TABLE IF NOT EXISTS agent_job_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id TEXT NOT NULL,
    chunk BLOB NOT NULL,
    stderr INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL,
    start_offset INTEGER NOT NULL DEFAULT 0,
    end_offset INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_agent_job_logs_offset ON agent_job_logs(job_id, start_offset);

CREATE TABLE IF NOT EXISTS scripts (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    kind TEXT NOT NULL,
    command TEXT NOT NULL,
    cwd TEXT NOT NULL DEFAULT '',
    stop_command TEXT NOT NULL DEFAULT '',
    schedule TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    restart_policy TEXT NOT NULL DEFAULT 'never',
    kill_on_agent_exit INTEGER NOT NULL DEFAULT 0,
    on_disconnect TEXT NOT NULL DEFAULT 'inherit',
    last_scheduled_at DATETIME,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    timeout_sec INTEGER NOT NULL DEFAULT 0,
    confirm_before_run INTEGER NOT NULL DEFAULT 0,
    exclusive INTEGER NOT NULL DEFAULT 0,
    params_json TEXT NOT NULL DEFAULT '[]'
);

CREATE TABLE IF NOT EXISTS script_targets (
    script_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    desired_state TEXT NOT NULL DEFAULT 'stopped',
    status TEXT NOT NULL DEFAULT 'idle',
    current_job_id TEXT NOT NULL DEFAULT '',
    consecutive_failures INTEGER NOT NULL DEFAULT 0,
    next_restart_at DATETIME,
    last_run_at DATETIME,
    last_status TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    command_override TEXT NOT NULL DEFAULT '',
    cwd_override TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (script_id, device_id),
    FOREIGN KEY (script_id) REFERENCES scripts(id) ON DELETE CASCADE,
    FOREIGN KEY (device_id) REFERENCES devices(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_script_targets_device ON script_targets(device_id);
`
