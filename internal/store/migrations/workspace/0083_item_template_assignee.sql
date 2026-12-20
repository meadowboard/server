-- The person or agent a template assigns new items to
-- (specs/item-templates.md). Null leaves new items unassigned.
ALTER TABLE item_templates ADD COLUMN assignee_actor_id uuid REFERENCES actors (id);
CREATE INDEX item_templates_assignee ON item_templates (assignee_actor_id) WHERE assignee_actor_id IS NOT NULL;
