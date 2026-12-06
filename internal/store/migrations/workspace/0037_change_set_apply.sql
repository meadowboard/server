-- Who applied a change set, when, and the configuration version it
-- produced (specs/change-sets.md, Apply).
ALTER TABLE change_sets ADD COLUMN applied_by_actor_id uuid REFERENCES actors (id);
ALTER TABLE change_sets ADD COLUMN applied_at timestamptz;
ALTER TABLE change_sets ADD COLUMN applied_config_version bigint;
