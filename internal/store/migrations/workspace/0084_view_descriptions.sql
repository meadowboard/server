-- What a view is for (specs/views.md), so people pick the right shared
-- view. Empty when not described.
ALTER TABLE views ADD COLUMN description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500);
