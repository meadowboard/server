-- Documents (specs/data-model.md): long-form pages that belong to a
-- project, such as specs, plans and meeting notes.
CREATE TABLE documents (
    id                    uuid PRIMARY KEY,
    project_id            uuid NOT NULL REFERENCES projects (id),
    title                 text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    body_md               text NOT NULL,
    created_by_actor_id   uuid NOT NULL REFERENCES actors (id),
    updated_by_actor_id   uuid NOT NULL REFERENCES actors (id),
    created_at            timestamptz NOT NULL,
    updated_at            timestamptz NOT NULL,
    version               bigint NOT NULL DEFAULT 1
);

CREATE INDEX documents_project ON documents (project_id, updated_at DESC, id DESC);
