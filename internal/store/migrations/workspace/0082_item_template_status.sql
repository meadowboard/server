-- The status a template gives new items (specs/item-templates.md). Null
-- leaves the project's default. Deleting the status clears it from every
-- template, as deleting a label removes it from every template.
ALTER TABLE item_templates ADD COLUMN status_id uuid;
ALTER TABLE item_templates ADD CONSTRAINT item_templates_status_fkey
    FOREIGN KEY (project_id, status_id) REFERENCES statuses (project_id, id) ON DELETE SET NULL (status_id);
CREATE INDEX item_templates_status ON item_templates (status_id) WHERE status_id IS NOT NULL;
