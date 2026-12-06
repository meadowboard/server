-- Custom fields an owner, admin or project manager defines
-- (specs/fields.md). Their values live in custom_field_values under the
-- namespace 'workspace'. Fields are archived, never deleted.
CREATE TABLE fields (
    id          uuid PRIMARY KEY,
    -- NULL for a workspace-wide field.
    project_id  uuid REFERENCES projects (id),
    key         text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{0,31}$'),
    name        text NOT NULL CHECK (name <> ''),
    type        text NOT NULL CHECK (type IN ('text', 'number', 'date', 'checkbox', 'url', 'select', 'multi_select', 'actor')),
    -- [{id, name, color}] in order, for select and multi_select.
    options     jsonb NOT NULL DEFAULT '[]',
    position    integer NOT NULL,
    archived_at timestamptz,
    version     bigint NOT NULL DEFAULT 1,
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL
);

-- A key names one field among the workspace-wide fields and those of a
-- project; mutations check across both scopes, these indexes within one.
CREATE UNIQUE INDEX fields_workspace_key ON fields (key) WHERE project_id IS NULL;
CREATE UNIQUE INDEX fields_project_key ON fields (project_id, key) WHERE project_id IS NOT NULL;
