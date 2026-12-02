-- What a proposal needs beyond its mutation: the project it targets (for
-- visibility, also when it creates an item), the proposer's rationale, the
-- base the proposed mutation is checked against, and the reviewer's note.
-- No proposals exist before this migration, so project_id can be required
-- straight away.
ALTER TABLE proposals ADD COLUMN project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE;
ALTER TABLE proposals ADD COLUMN rationale_md text;
ALTER TABLE proposals ADD COLUMN base_item_version bigint CHECK (base_item_version >= 1);
ALTER TABLE proposals ADD COLUMN review_note_md text;
CREATE INDEX proposals_project ON proposals (project_id, created_at);
