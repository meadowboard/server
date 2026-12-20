-- meadowboard:no-transaction
-- Validates the resolution checks without blocking reads or writes.
ALTER TABLE comments VALIDATE CONSTRAINT comments_resolved_by;
ALTER TABLE comments VALIDATE CONSTRAINT comments_resolved_top_level;
