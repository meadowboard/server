-- Saved views (specs/views.md): a filter, grouping, order and layout,
-- shared with everyone who can see its scope or personal to its owner.
CREATE TABLE views (
    id             uuid PRIMARY KEY,
    name           text NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    scope_kind     text NOT NULL CHECK (scope_kind IN ('workspace', 'team', 'project')),
    team_id        uuid REFERENCES teams (id),
    project_id     uuid REFERENCES projects (id),
    owner_actor_id uuid NOT NULL REFERENCES actors (id),
    shared         boolean NOT NULL,
    layout         text NOT NULL CHECK (layout IN ('list', 'board', 'table', 'timeline')),
    filter         jsonb NOT NULL,
    group_by       text,
    sub_group_by   text,
    order_field    text NOT NULL,
    order_desc     boolean NOT NULL,
    properties     text[] NOT NULL,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1,
    CHECK ((scope_kind = 'workspace' AND team_id IS NULL AND project_id IS NULL)
        OR (scope_kind = 'team' AND team_id IS NOT NULL AND project_id IS NULL)
        OR (scope_kind = 'project' AND project_id IS NOT NULL AND team_id IS NULL)),
    CHECK (sub_group_by IS NULL OR (group_by IS NOT NULL AND sub_group_by <> group_by))
);

CREATE INDEX views_team ON views (team_id) WHERE team_id IS NOT NULL;
CREATE INDEX views_project ON views (project_id) WHERE project_id IS NOT NULL;
CREATE INDEX views_owner ON views (owner_actor_id) WHERE NOT shared;
