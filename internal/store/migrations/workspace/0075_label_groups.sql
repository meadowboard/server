-- Label groups (specs/data-model.md): a label can belong to a group, which
-- is itself a label of the same project. Items carry at most one label of
-- a group. The foreign key is added NOT VALID, so adding it doesn't scan
-- labels; every existing row has no group.
ALTER TABLE labels ADD COLUMN parent_label_id uuid,
    ADD CONSTRAINT labels_parent FOREIGN KEY (project_id, parent_label_id) REFERENCES labels (project_id, id) NOT VALID,
    ADD CONSTRAINT labels_parent_not_self CHECK (parent_label_id <> id) NOT VALID;

CREATE INDEX labels_parent ON labels (parent_label_id) WHERE parent_label_id IS NOT NULL;
