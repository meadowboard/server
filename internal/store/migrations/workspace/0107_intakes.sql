-- Intakes (specs/intakes.md): the ways people outside the workspace reach
-- a project's team, such as "Support" or "Security reports".
CREATE TABLE intakes (
    id             uuid PRIMARY KEY,
    project_id     uuid NOT NULL REFERENCES projects (id),
    kind           text NOT NULL CHECK (kind IN ('support', 'security')),
    name           text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    key            text NOT NULL CHECK (key ~ '^[a-z0-9]([a-z0-9-]*[a-z0-9])?$' AND char_length(key) <= 40),
    description_md text NOT NULL CHECK (char_length(description_md) <= 5000),
    accepting      boolean NOT NULL,
    reply_name     text NOT NULL CHECK (reply_name IN ('workspace', 'person')),
    retention_days integer NOT NULL CHECK (retention_days BETWEEN 30 AND 3650),
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1
);

CREATE UNIQUE INDEX intakes_name ON intakes (lower(name));
CREATE UNIQUE INDEX intakes_key ON intakes (key);
CREATE INDEX intakes_project ON intakes (project_id);

-- The people and agents who handle an intake.
CREATE TABLE intake_handlers (
    intake_id uuid NOT NULL REFERENCES intakes (id) ON DELETE CASCADE,
    actor_id  uuid NOT NULL REFERENCES actors (id),
    PRIMARY KEY (intake_id, actor_id)
);

CREATE INDEX intake_handlers_actor ON intake_handlers (actor_id);
