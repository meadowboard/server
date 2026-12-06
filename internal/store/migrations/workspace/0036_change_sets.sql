-- Configuration change sets (specs/change-sets.md): ordered configuration
-- mutations drafted together and applied together by an owner or admin.
CREATE TABLE change_sets (
    id                    uuid PRIMARY KEY,
    title                 text NOT NULL,
    rationale_md          text,
    author_actor_id       uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    status                text NOT NULL CHECK (status IN ('open', 'applied', 'discarded')),
    -- Ordered steps: [{name, version, args}], always read and written whole.
    steps                 jsonb NOT NULL,
    -- The ids the server chose for {"$new": alias} placeholders.
    aliases               jsonb NOT NULL DEFAULT '{}',
    evidence              jsonb,
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    version               bigint NOT NULL DEFAULT 1
);

CREATE INDEX change_sets_created ON change_sets (created_at DESC, id DESC);
CREATE INDEX change_sets_author ON change_sets (author_actor_id, created_at DESC);
