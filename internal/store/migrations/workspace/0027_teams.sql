-- Teams (specs/teams.md): groups of people and agents with the projects
-- they work on. Members of a team see its projects, as project members do.
CREATE TABLE teams (
    id             uuid PRIMARY KEY,
    key            text NOT NULL UNIQUE CHECK (key ~ '^[A-Z][A-Z0-9]{1,9}$'),
    name           text NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    description_md text NOT NULL DEFAULT '',
    color_token    text NOT NULL DEFAULT 'gray'
        CHECK (color_token IN ('gray', 'red', 'orange', 'yellow', 'green', 'teal', 'blue', 'purple', 'pink')),
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1
);

CREATE TABLE team_members (
    team_id    uuid NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    actor_id   uuid NOT NULL REFERENCES actors (id),
    added_by   uuid NOT NULL REFERENCES actors (id),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (team_id, actor_id)
);

CREATE INDEX team_members_actor ON team_members (actor_id);

-- The table is new, so the foreign key is checked against no rows.
ALTER TABLE projects ADD COLUMN team_id uuid REFERENCES teams (id);
