-- Explicit choices to follow a project's updates or not
-- (specs/notifications.md, Following projects). Without a row, a
-- project's lead and members follow it.
CREATE TABLE project_follows (
    project_id uuid NOT NULL REFERENCES projects (id),
    actor_id   uuid NOT NULL REFERENCES actors (id),
    following  boolean NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, actor_id)
);
