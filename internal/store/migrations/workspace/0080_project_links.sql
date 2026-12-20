-- Project links (specs/data-model.md): web pages a project points to, such
-- as a design file, a dashboard or a chat channel.
CREATE TABLE project_links (
    id                  uuid PRIMARY KEY,
    project_id          uuid NOT NULL REFERENCES projects (id),
    url                 text NOT NULL CHECK (url ~ '^https://'),
    title               text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    created_by_actor_id uuid NOT NULL REFERENCES actors (id),
    created_at          timestamptz NOT NULL
);

CREATE INDEX project_links_project ON project_links (project_id, created_at, id);
