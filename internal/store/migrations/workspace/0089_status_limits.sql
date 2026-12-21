-- A status's limit on how many items it should hold (specs/data-model.md,
-- Limits), or NULL for none.
ALTER TABLE statuses ADD COLUMN wip_limit integer CHECK (wip_limit BETWEEN 1 AND 999);
