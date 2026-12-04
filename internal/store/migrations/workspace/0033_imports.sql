-- Imports (specs/export.md, Importing).

-- An imported person who is not mapped to an actor of this workspace
-- becomes a disabled human without an account: it keeps history readable
-- but can never sign in.
ALTER TABLE actors DROP CONSTRAINT actors_check;
ALTER TABLE actors ADD CONSTRAINT actors_check
    CHECK ((kind = 'human' OR account_id IS NULL) AND (account_id IS NOT NULL OR kind <> 'human' OR status = 'disabled'));

-- The import that wrote an event, if any.
ALTER TABLE events ADD COLUMN import_id uuid;

CREATE TABLE imports (
    id                    uuid PRIMARY KEY,
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    dry_run               boolean NOT NULL,
    remap                 boolean NOT NULL,
    actor_map             jsonb NOT NULL DEFAULT '{}',
    status                text NOT NULL CHECK (status IN ('validating', 'applying', 'done', 'failed')),
    -- The uploaded document, gzip-compressed. Once validated it is
    -- replaced by the prepared document (ids remapped, actors mapped), so
    -- a retry writes the same ids. Deleted when the job finishes.
    document              bytea,
    applied_projects      uuid[] NOT NULL DEFAULT '{}',
    attempts              integer NOT NULL DEFAULT 0,
    lease_until           timestamptz,
    counts                jsonb NOT NULL DEFAULT '{}',
    problems              jsonb NOT NULL DEFAULT '[]',
    created_at            timestamptz NOT NULL,
    finished_at           timestamptz,
    CHECK ((status IN ('done', 'failed')) = (finished_at IS NOT NULL))
);

CREATE INDEX imports_unfinished ON imports (created_at) WHERE finished_at IS NULL;

-- Events from an imported document: read-only history, never replayed.
CREATE TABLE imported_events (
    import_id   uuid NOT NULL REFERENCES imports (id),
    position    integer NOT NULL,
    subject_id  uuid NOT NULL,
    item_id     uuid, -- the item the event is about, for its timeline
    occurred_at timestamptz NOT NULL,
    event       jsonb NOT NULL,
    created_at  timestamptz NOT NULL,
    PRIMARY KEY (import_id, position)
);

CREATE INDEX imported_events_item ON imported_events (item_id, occurred_at) WHERE item_id IS NOT NULL;
