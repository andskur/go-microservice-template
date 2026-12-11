# Database Migrations

This directory contains SQL migration files managed by [golang-migrate](https://github.com/golang-migrate/migrate).

## Structure

- Migrations are numbered sequentially: `000001`, `000002`, etc.
- Each migration has two files:
  - `*.up.sql` - Applied when migrating forward
  - `*.down.sql` - Applied when rolling back

## Embedded in the binary

`embed.go` embeds every `*.sql` file here into the service binary, and the
`migrate` subcommand applies them with golang-migrate (same file format and
`schema_migrations` table as the golang-migrate CLI). It reads the same
`database.*` config as the repository module, so it works in the scratch image:

```bash
<binary> migrate up          # apply all pending migrations (Argo CD PreSync: <image> migrate up)
<binary> migrate down N      # roll back the last N migrations
<binary> migrate version     # print the current version
<binary> migrate force V     # set the version after fixing a dirty state
```

`migrate` without a subcommand, or with an unknown one, exits non-zero. To force
version -1 (no migrations applied), pass it after `--`: `migrate force -- -1`.

Socket reads and writes during `migrate` use `database.migrate_timeout`
(`DATABASE_MIGRATE_TIMEOUT`, default `15m`), not the service's `read_timeout` (10s), so an
index build or backfill is not cut off and left dirty. Keep it below the deploy Job's
`activeDeadlineSeconds`; a SIGTERM stops after the current migration.

New files are picked up on the next build; no other registration is needed.

A service without a database (e.g. an API gateway) deletes this directory together with
`cmd/migrate`, `internal/dbmigrate`, the `migrate.Cmd(app)` registration in
`cmd/microservice-template.go` and the compose `migrate` service: `embed.go` does not compile
without any `*.sql` file.

## Usage

### Create new migration
```bash
make migrate-create NAME=add_user_roles
```

### Apply migrations
```bash
make migrate-up
```

### Roll back migrations
```bash
make migrate-down        # last one
make migrate-down N=2    # last two
```

### Check current version
```bash
make migrate-version
```

### Force version (recovery from dirty state)
```bash
make migrate-force VERSION=2
```

### Drop all tables (⚠️ DANGER)
```bash
make migrate-drop
```

## Guidelines

- **Always test down migrations** - ensure they cleanly reverse up migrations
- **Keep migrations small** - one logical change per migration
- **Don't modify applied migrations** - create new migrations to fix issues
- **Use IF EXISTS/IF NOT EXISTS** - makes migrations idempotent and safe to re-run
- **Order matters** - migrations run in numerical order
- **Test locally first** - verify migrations work before committing

## Schema Overview

- `000001_initial_migration` - Creates `update_updated_at_column()` trigger function
- `000002_users_table` - Creates users table with status enum, indexes, and update trigger
- `000003_users_timestamptz` - Converts `users.created_at`/`updated_at` to `timestamptz` (existing values interpreted as UTC).
  Added as a new migration instead of editing `000002`, so databases that already applied `000002` pick it up.

## Template migrations and your service

- **`000001`-`000003` are the template's example.** `000001` adds the `update_updated_at_column()` trigger
  function that most tables reuse. **`000002` and `000003` are the users example; replace both.** A service
  that replaces the users table deletes `000002_users_table` *and* `000003_users_timestamptz` (it alters
  `users`), then adds its own tables starting at `000002`.
- **After the first template sync, your service owns the numbering here.** Template sync is a plain
  `git merge`, so a numbered file added by the template later would collide with your own `000004`
  (golang-migrate refuses duplicate versions) and would change your schema. The template therefore keeps
  optional examples out of the sequence, under `docs/examples/`, and does not add numbered migrations that
  alter service tables. If a sync ever brings one in, renumber or delete it before deploying.
- **`000003` is a template exception, not a pattern.** `ALTER COLUMN ... TYPE timestamptz` rewrites the table
  under an `ACCESS EXCLUSIVE` lock: fine for the small example table, but it blocks reads and writes on a real
  one. It also reads old `timestamp` values as UTC (`AT TIME ZONE 'UTC'`); values written by
  `DEFAULT CURRENT_TIMESTAMP` used the session `TimeZone`, so this only holds if the server ran in UTC.
  A service with data uses expand/contract: add a new column, backfill it, switch reads and writes, and drop
  the old column in a later migration.
- **pgvector is opt-in.** No migration here creates the `vector` extension. The example migration and model
  are in [`docs/examples/pgvector`](../../docs/examples/pgvector/README.md); copy them in to opt in.
- **Extensions** (`CREATE EXTENSION`) need privileges a service login usually lacks: create them in the
  infrastructure / database bootstrap step; migrations only check `pg_extension`.
- **CI** runs the migrations up, `down -all` and up again (`<binary> migrate up`) as a non-superuser that owns
  its database, so a broken down migration or a privilege problem fails the pull request.

Use `timestamptz` for all new timestamp columns. The docker-compose Postgres image is `pgvector/pgvector:0.8.1-pg16`
(plain PostgreSQL 16 plus the extension, available but not installed).

## Migration Naming Convention

Use descriptive names that indicate the change:
- ✅ Good: `add_user_roles`, `create_sessions_table`, `add_email_verification`
- ❌ Bad: `update`, `fix`, `new_stuff`
