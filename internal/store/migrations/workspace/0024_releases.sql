-- Releases (specs/data-model.md): named deliveries of a project, which
-- items are planned for through items.release_id.
CREATE TABLE releases (
    id             uuid PRIMARY KEY,
    project_id     uuid NOT NULL REFERENCES projects (id),
    name           text NOT NULL CHECK (name <> '' AND char_length(name) <= 100),
    description_md text NOT NULL DEFAULT '',
    starts_on      date,
    target_on      date,
    released_at    timestamptz,
    created_at     timestamptz NOT NULL,
    updated_at     timestamptz NOT NULL,
    version        bigint NOT NULL DEFAULT 1,
    UNIQUE (project_id, id),
    CHECK (target_on >= starts_on)
);

CREATE UNIQUE INDEX releases_project_name ON releases (project_id, lower(name));

-- The table is new, so the foreign key is checked against no rows.
ALTER TABLE items
    ADD COLUMN release_id uuid,
    ADD CONSTRAINT items_release FOREIGN KEY (project_id, release_id) REFERENCES releases (project_id, id);
