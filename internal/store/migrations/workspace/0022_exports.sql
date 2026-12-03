-- Export jobs (specs/export.md). The document is kept gzip-compressed
-- until expires_at, then deleted; the job row stays as a record.
CREATE TABLE exports (
    id                    uuid PRIMARY KEY,
    -- Who started the export, and the role and scopes it was started
    -- with, which decide what it contains.
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    role                  text NOT NULL,
    scopes                text[] NOT NULL,
    all_scopes            boolean NOT NULL,
    -- null for every project the caller can see.
    projects              uuid[],
    include_events        boolean NOT NULL,
    status                text NOT NULL CHECK (status IN ('running', 'ready', 'failed')),
    attempts              integer NOT NULL DEFAULT 0,
    lease_until           timestamptz,
    seq                   bigint,
    counts                jsonb,
    document              bytea,
    -- The key that signs download URLs; never returned.
    download_key          bytea NOT NULL,
    created_at            timestamptz NOT NULL,
    ready_at              timestamptz,
    expires_at            timestamptz,
    CHECK ((status = 'ready') = (ready_at IS NOT NULL))
);

CREATE INDEX exports_running ON exports (created_at) WHERE status = 'running';
