-- When an item was archived (archiveItem); NULL while it is not
-- (specs/data-model.md). Nullable with no default, so adding it does not
-- rewrite the items table.
ALTER TABLE items ADD COLUMN archived_at timestamptz;
