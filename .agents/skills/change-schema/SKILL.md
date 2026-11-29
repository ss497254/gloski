---
name: change-schema
description: Change the Gloski master's SQLite schema with a numbered migration. Use when adding or altering a table, column or index, or changing what a stored status or field means.
---

# Change the database schema

The master's state is one SQLite file opened through `modernc.org/sqlite`.
Schema changes are numbered migrations in `server/internal/database/migrations.go`.
Version 1 is a baseline that creates the current schema. Future changes append
version 2, 3, …; never edit the baseline.

## Steps

1. Append a migration to the `migrations` list with the next `version` number and
   a `name`. Use `sql` for plain statements, or `apply` with a function when
   existing rows need a backfill or the change depends on the current schema.
2. Make it safe to run on a database that already has data: `IF NOT EXISTS`,
   a default for a new `NOT NULL` column, and a backfill for existing rows.
3. Update the store package that owns the table (`fleet`, `jobs`, `scripts`,
   `checks`, `metrics`, `actions`) and its tests.
4. Update `docs/data-model.md` in the same change.
5. Run `cd server && go test ./internal/database/... ./internal/<store>/...`,
   then the `verify` skill.
6. Test the upgrade, not only a fresh database: with `bin/gloski` still built
   from the code before your change, run `scripts/live.sh up` and create some
   data. Kill only the master (the PID in `<live dir>/master.pid`), run the
   build again, run `scripts/live.sh up` once more (it reuses the data
   directory) and check the data is intact.

## Traps

- Pragmas go in the DSN as `_pragma=name(value)`. Any other spelling is
  ignored without an error.
- Pending and running jobs are never pruned; finished jobs are pruned after 30
  days. Job logs are capped at 10 MB per job.
- Heartbeats must not write to the database. Live stats stay in memory and are
  saved once a minute and on disconnect.
- `logs.db` is a separate file owned by `server/internal/logstore`; it is not
  part of these migrations and is not backed up.
