-- Initiatives (specs/initiatives.md): workspace-wide goals that group
-- projects, possibly of several teams, toward one outcome.
CREATE TABLE initiatives (
    id             uuid PRIMARY KEY,
    name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    description_md text NOT NULL,
    status         text NOT NULL CHECK (status IN ('planned', 'active', 'completed')),
    lead_actor_id  uuid REFERENCES actors (id),
    target_on      date,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX initiatives_name ON initiatives (lower(name));

CREATE TABLE initiative_projects (
    initiative_id uuid NOT NULL REFERENCES initiatives (id) ON DELETE CASCADE,
    project_id    uuid NOT NULL REFERENCES projects (id),
    created_at    timestamptz NOT NULL,
    PRIMARY KEY (initiative_id, project_id)
);

CREATE INDEX initiative_projects_project ON initiative_projects (project_id);
