package database

import (
	"database/sql"
	"fmt"
	"log/slog"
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
			if m.after != "" {
				// The migration is already recorded and the schema is correct,
				// so a failure here only means space was not reclaimed.
				if _, err := d.db.Exec(m.after); err != nil {
					slog.Warn("post-migration step failed", "version", m.version, "step", m.after, "error", err)
				}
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
	// after runs once the migration has committed, outside any transaction.
	// VACUUM needs this: SQLite refuses it inside one.
	after string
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

// migrations is the list of database migrations, applied in order. Version 1
// is the historical baseline as first shipped; later versions drop what the
// slim design removed (the check_results, metric_samples and agent_job_logs
// tables and the stats_json, on_disconnect, kill_on_agent_exit and detached
// columns), so a fresh install briefly creates then drops those — kept so
// existing databases upgrade in place instead of being rebuilt.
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
	{
		// The database holds only state worth keeping. Job output moved to
		// files, and metric samples, check results and device stats live in
		// memory. Dropping tables does not shrink a SQLite file, hence VACUUM.
		version: 3,
		name:    "slim_database",
		sql: `
DROP TABLE IF EXISTS agent_job_logs;
DROP TABLE IF EXISTS metric_samples;
DROP TABLE IF EXISTS check_results;
ALTER TABLE devices DROP COLUMN stats_json;
`,
		after: `VACUUM`,
	},
	{
		// Agents no longer outlive the master or keep detached services, so the
		// per-device and per-script disconnect policy and the detached flag mean
		// nothing. None of these columns is indexed.
		version: 4,
		name:    "drop_disconnect_policy",
		sql: `
ALTER TABLE devices DROP COLUMN on_disconnect;
ALTER TABLE devices DROP COLUMN disconnect_grace_sec;
ALTER TABLE scripts DROP COLUMN kill_on_agent_exit;
ALTER TABLE scripts DROP COLUMN on_disconnect;
ALTER TABLE agent_jobs DROP COLUMN detached;
`,
	},
	{
		// Managed services can carry a separate healthcheck script. The
		// master runs it periodically while the service runs (shell probe,
		// agent-side); consecutive failures past the threshold restart the
		// service depending on its restart policy. Runtime counters are per
		// target, next to the other reconciler state.
		version: 5,
		name:    "service_healthcheck",
		sql: `
ALTER TABLE scripts ADD COLUMN healthcheck_command TEXT NOT NULL DEFAULT '';
ALTER TABLE scripts ADD COLUMN healthcheck_interval_sec INTEGER NOT NULL DEFAULT 0;
ALTER TABLE scripts ADD COLUMN healthcheck_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE script_targets ADD COLUMN last_health_at DATETIME;
ALTER TABLE script_targets ADD COLUMN health_failures INTEGER NOT NULL DEFAULT 0;
ALTER TABLE script_targets ADD COLUMN health_error TEXT NOT NULL DEFAULT '';
`,
	},
	{
		// Indexes for the queries the dashboard and background loops run
		// constantly: a device's job history, problem jobs, deployment
		// lookup by host/port, and due-script scans. All IF NOT EXISTS so a
		// database that already grew any of them by hand still migrates.
		version: 6,
		name:    "query_indexes",
		sql: `
CREATE INDEX IF NOT EXISTS idx_agent_jobs_device_created ON agent_jobs(device_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_agent_jobs_status_created ON agent_jobs(status, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_deployments_host_port ON deployments(host, ssh_port);
CREATE INDEX IF NOT EXISTS idx_deployments_created ON deployments(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_scripts_kind_enabled ON scripts(kind, enabled);
`,
	},
	{
		// A service target keeps the job of its most recent run after the
		// job finishes and current_job_id is cleared, so the dashboard can
		// link the last run's log. Backfilled from any live current job.
		version: 7,
		name:    "target_last_job",
		sql: `
ALTER TABLE script_targets ADD COLUMN last_job_id TEXT NOT NULL DEFAULT '';
UPDATE script_targets SET last_job_id = current_job_id WHERE current_job_id <> '';
`,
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
