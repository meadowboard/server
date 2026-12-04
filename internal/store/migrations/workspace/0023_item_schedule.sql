-- Planned start and due days and an estimate for items (specs/data-model.md).
-- All three are optional, so the columns are nullable and the table is not
-- rewritten.
ALTER TABLE items
    ADD COLUMN start_on date,
    ADD COLUMN due_on   date,
    ADD COLUMN estimate integer,
    ADD CONSTRAINT items_due_after_start CHECK (due_on >= start_on),
    ADD CONSTRAINT items_estimate_range CHECK (estimate BETWEEN 0 AND 1000);
