-- meadowboard:no-transaction
-- Validates the label group constraints without blocking reads or writes.
ALTER TABLE labels VALIDATE CONSTRAINT labels_parent;
ALTER TABLE labels VALIDATE CONSTRAINT labels_parent_not_self;
