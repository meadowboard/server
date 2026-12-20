-- What a label means (specs/data-model.md), so people and agents pick the
-- right one. Empty when not described.
ALTER TABLE labels ADD COLUMN description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500);
