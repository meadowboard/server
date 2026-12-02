# 1. Schema migrations

Status: accepted

## Context

Meadowboard has one control-plane database and one database per workspace. A hosted deployment can have thousands of workspace databases, and a self-hosted one usually has one. Every database must reach the schema the running release expects, several server instances may start at the same time, and one broken workspace must not block the rest.

## Decision

- Migrations are plain SQL files embedded in the binary, named `NNNN_description.sql`, numbered from `0001` with no gaps. There are two sets: control plane and workspace.
- Forward-only. There are no down migrations; mistakes are fixed with a new migration.
- Each migration runs in its own transaction together with the row that records it in `schema_migrations`. A file starting with `-- meadowboard:no-transaction` runs outside a transaction, for `CREATE INDEX CONCURRENTLY`; such a migration must be a single idempotent statement.
- `schema_migrations` stores a SHA-256 checksum of each applied file. Editing an applied migration, or running an older release against a database migrated by a newer one, is an error rather than a silent skip.
- A PostgreSQL advisory lock serialises migration runs against the same database.
- The tenant migrator migrates the control plane first and stops if that fails. It then migrates each workspace database, keeps going past failures and reports every failed workspace.
- The runner is a small amount of code in `internal/store` instead of a third-party migration library, so that SQL stays inside the store, the per-workspace orchestration lives next to it, and no dependency is added.

## Consequences

- Rolling back a release that added a migration means restoring from backup or writing a forward fix; there is no automatic down path.
- Migrations must be safe on live databases (nullable columns or constant defaults, concurrent index builds, backfills in separate jobs), as described in the `add-migration` skill.
- Running workspace migrations in parallel and resuming large fleets are left for later; the migrator currently runs workspaces one after another.
