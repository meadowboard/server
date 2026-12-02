-- Who may see a private project, and who has explicit access to a
-- confidential or embargoed item. See specs/permissions.md.

CREATE TABLE project_members (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    actor_id   uuid NOT NULL REFERENCES actors (id),
    added_by   uuid NOT NULL REFERENCES actors (id),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (project_id, actor_id)
);

CREATE INDEX project_members_actor ON project_members (actor_id);

CREATE TABLE item_access (
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    actor_id   uuid NOT NULL REFERENCES actors (id),
    granted_by uuid NOT NULL REFERENCES actors (id),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (item_id, actor_id)
);

CREATE INDEX item_access_actor ON item_access (actor_id);
