-- Automations: rules that run item mutations when items change
-- (specs/automations.md). Each runs for the owner or admin who last
-- applied a change to it.
CREATE TABLE automations (
    id                   uuid PRIMARY KEY,
    -- NULL for an automation of every project.
    project_id           uuid REFERENCES projects (id),
    name                 text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    enabled              boolean NOT NULL,
    trigger_event        text NOT NULL CHECK (trigger_event IN ('item.created', 'item.updated', 'comment.created')),
    trigger_changed      text CHECK (trigger_changed IS NULL OR trigger_event = 'item.updated'),
    -- The ItemFilter as submitted; NULL matches every item.
    trigger_filter       jsonb,
    -- [{name, version, args}], read and written whole.
    actions              jsonb NOT NULL,
    run_as_actor_id      uuid NOT NULL REFERENCES actors (id),
    disabled_reason      text CHECK (disabled_reason IS NULL OR (disabled_reason = 'failing' AND NOT enabled)),
    consecutive_failures integer NOT NULL DEFAULT 0,
    last_failure_at      timestamptz,
    last_failure_reason  text,
    last_failure_action  integer,
    version              bigint NOT NULL DEFAULT 1,
    created_at           timestamptz NOT NULL,
    updated_at           timestamptz NOT NULL
);

CREATE INDEX automations_trigger ON automations (trigger_event) WHERE enabled;
CREATE INDEX automations_project ON automations (project_id);
