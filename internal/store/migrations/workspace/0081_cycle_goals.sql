-- What a cycle sets out to achieve (specs/data-model.md). Empty when the
-- cycle has no goal.
ALTER TABLE cycles ADD COLUMN goal text NOT NULL DEFAULT '' CHECK (char_length(goal) <= 500);
