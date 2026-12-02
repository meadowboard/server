-- Workspace database: projects, their statuses and cycles, items, labels
-- and item links. See specs/data-model.md.

CREATE TABLE projects (
    id               uuid PRIMARY KEY,
    key              text NOT NULL UNIQUE CHECK (key ~ '^[A-Z][A-Z0-9]{1,9}$'),
    name             text NOT NULL CHECK (name <> ''),
    visibility       text NOT NULL CHECK (visibility IN ('workspace', 'private', 'public')),
    -- The number the next item in this project gets. Taken and incremented
    -- under the project row lock, so numbers never repeat.
    next_item_number integer NOT NULL DEFAULT 1 CHECK (next_item_number >= 1),
    archived_at      timestamptz,
    created_at       timestamptz NOT NULL,
    updated_at       timestamptz NOT NULL,
    version          bigint NOT NULL DEFAULT 1
);

CREATE TABLE statuses (
    id         uuid PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects (id),
    name_key   text NOT NULL CHECK (name_key <> ''),
    category   text NOT NULL CHECK (category IN ('backlog', 'todo', 'in_progress', 'done', 'cancelled')),
    position   integer NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version    bigint NOT NULL DEFAULT 1,
    -- Lets items reference (project_id, id), so an item's status always
    -- belongs to the item's project.
    UNIQUE (project_id, id)
);

CREATE INDEX statuses_project_position ON statuses (project_id, position);

CREATE TABLE cycles (
    id         uuid PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects (id),
    name       text NOT NULL CHECK (name <> ''),
    starts_on  date NOT NULL,
    ends_on    date NOT NULL CHECK (ends_on >= starts_on),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    version    bigint NOT NULL DEFAULT 1,
    UNIQUE (project_id, id)
);

CREATE TABLE items (
    id                uuid PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects (id),
    number            integer NOT NULL CHECK (number >= 1),
    title             text NOT NULL CHECK (title <> '' AND char_length(title) <= 500),
    body_md           text NOT NULL DEFAULT '',
    status_id         uuid NOT NULL,
    -- 0 none, 1 urgent, 2 high, 3 medium, 4 low.
    priority          smallint NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 4),
    assignee_actor_id uuid REFERENCES actors (id),
    cycle_id          uuid,
    parent_item_id    uuid REFERENCES items (id),
    confidential      boolean NOT NULL DEFAULT false,
    embargo_until     timestamptz,
    created_by        uuid NOT NULL REFERENCES actors (id),
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    version           bigint NOT NULL DEFAULT 1,
    UNIQUE (project_id, number),
    FOREIGN KEY (project_id, status_id) REFERENCES statuses (project_id, id),
    FOREIGN KEY (project_id, cycle_id) REFERENCES cycles (project_id, id),
    CHECK (parent_item_id IS NULL OR parent_item_id <> id)
);

CREATE INDEX items_project_status ON items (project_id, status_id);
CREATE INDEX items_assignee ON items (assignee_actor_id) WHERE assignee_actor_id IS NOT NULL;
CREATE INDEX items_parent ON items (parent_item_id) WHERE parent_item_id IS NOT NULL;
CREATE INDEX items_cycle ON items (cycle_id) WHERE cycle_id IS NOT NULL;

CREATE TABLE labels (
    id          uuid PRIMARY KEY,
    project_id  uuid NOT NULL REFERENCES projects (id),
    name        text NOT NULL CHECK (name <> ''),
    color_token text NOT NULL CHECK (color_token <> ''),
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    version     bigint NOT NULL DEFAULT 1,
    UNIQUE (project_id, name),
    UNIQUE (project_id, id)
);

CREATE TABLE item_labels (
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    label_id   uuid NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (item_id, label_id)
);

CREATE INDEX item_labels_label ON item_labels (label_id);

CREATE TABLE item_links (
    from_item_id uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    to_item_id   uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('blocks', 'relates', 'duplicates')),
    created_at   timestamptz NOT NULL,
    PRIMARY KEY (from_item_id, to_item_id, kind),
    CHECK (from_item_id <> to_item_id)
);

CREATE INDEX item_links_to ON item_links (to_item_id);
