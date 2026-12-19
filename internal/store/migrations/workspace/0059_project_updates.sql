-- Project updates (specs/data-model.md): short posts on how a project is
-- going, each with a health (on track, at risk or off track).
CREATE TABLE project_updates (
    id                    uuid PRIMARY KEY,
    project_id            uuid NOT NULL REFERENCES projects (id),
    author_actor_id       uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    health                text NOT NULL CHECK (health IN ('on_track', 'at_risk', 'off_track')),
    body_md               text NOT NULL CHECK (body_md <> ''),
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    version               bigint NOT NULL DEFAULT 1
);

CREATE INDEX project_updates_project ON project_updates (project_id, created_at DESC, id DESC);
