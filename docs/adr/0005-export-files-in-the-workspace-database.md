# 5. Export files in the workspace database

Status: accepted

## Context

An export (`specs/export.md`) is built in the background and downloaded later, for up to 7 days. The file needs to live somewhere every server instance can read. The server has no object storage today: its only state is PostgreSQL, and a deployment is one binary and a database.

## Decision

- The export document is stored gzip-compressed in the `exports` table of the workspace's own database, next to the job, and deleted by the retention sweep when it expires. The job row stays as a record.
- Download URLs are signed with a random key kept per export (HMAC-SHA256 over the export id and the URL's expiry), so they need no server-wide key and stop working when the export is deleted.
- The worker that builds exports claims one job at a time with a lease, like the outbox workers, so any instance can build it and a crashed build is retried.

## Consequences

- Exports work in every deployment without extra infrastructure, and the data never leaves the workspace's database, which keeps tenancy rule 9.
- A very large workspace makes a large row. JSON compresses well, and PostgreSQL stores large values out of line, so this is acceptable for the workspaces the server targets now. When object storage becomes an option, `store` can keep the file there behind the same methods.
