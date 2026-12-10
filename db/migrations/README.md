# Database Migrations

This directory contains SQL migration files managed by [golang-migrate](https://github.com/golang-migrate/migrate).

## Structure

- Migrations are numbered sequentially: `000001`, `000002`, etc.
- Each migration has two files:
  - `*.up.sql` - Applied when migrating forward
  - `*.down.sql` - Applied when rolling back

## Usage

### Create new migration
```bash
make migrate-create NAME=add_user_roles
```

### Apply migrations
```bash
make migrate-up
```

### Rollback last migration
```bash
make migrate-down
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
- `000004_documents_pgvector_example` - Optional pgvector example: creates the `vector` extension, a `documents`
  table with `embedding vector(3)` and an HNSW index, but only when the extension is available on the server
  (`pg_available_extensions`); on plain PostgreSQL it is a no-op. Backs `models.Document`. Delete it (and the model)
  if you do not need vector search. The down migration drops the table and leaves the extension installed.

Use `timestamptz` for all new timestamp columns. The docker-compose Postgres image is `pgvector/pgvector:0.8.1-pg16`.

## Migration Naming Convention

Use descriptive names that indicate the change:
- ✅ Good: `add_user_roles`, `create_sessions_table`, `add_email_verification`
- ❌ Bad: `update`, `fix`, `new_stuff`
