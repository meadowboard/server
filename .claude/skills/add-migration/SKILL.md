---
name: add-migration
description: Use when a Meadowboard change needs a database schema change in the control-plane or workspace databases.
---

# Add a database migration

Migrations always need the maintainer's review (AGENTS.md section 8). Open the PR as a draft.

## Decide which database

- **Workspace database:** anything a workspace owns (items, events, apps…). The tenant migrator runs it against every workspace database.
- **Control-plane database:** accounts, routing, billing only. Never put workspace data here, and never write a query that spans workspaces.

## Rules

- One migration per logical change, forward-only, numbered in sequence. No down migrations; fix forward.
- Must run on Postgres 16 (the minimum) and the latest release. Use portable SQL; Postgres-specific features only behind named store methods.
- Must be safe on a live database with many workspaces:
  - Add columns as nullable or with a constant default; backfill in a separate job, then add constraints.
  - Create indexes `CONCURRENTLY` (in their own migration, outside a transaction).
  - No long table rewrites or locks on `items`, `events` or `outbox`.
- New tables get `id uuid` (UUIDv7 from Go, never generated in SQL), `created_at`, and the provenance columns the data model requires.
- Update `specs/data-model.md` in the same PR.

## Test

- Integration test that migrates an empty database and a database with fixture data from the previous migration.
- Run the store tests against both Postgres versions.
- Test the tenant migrator with at least two workspace databases, including one that fails mid-way: the others must finish and the failure must be reported, not hidden.
