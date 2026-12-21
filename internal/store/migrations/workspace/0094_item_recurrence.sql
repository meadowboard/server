-- Recurring items (specs/mutations/setItemRecurrence.md): how an item
-- repeats. The three columns are set together or all null, and only on an
-- item with a due day.
ALTER TABLE items ADD COLUMN recurrence_frequency text CHECK (recurrence_frequency IN ('daily', 'weekly', 'monthly', 'yearly'));
ALTER TABLE items ADD COLUMN recurrence_interval integer CHECK (recurrence_interval BETWEEN 1 AND 99);
ALTER TABLE items ADD COLUMN recurrence_anchor_on date;
ALTER TABLE items ADD CONSTRAINT items_recurrence_complete CHECK (
    (recurrence_frequency IS NULL) = (recurrence_interval IS NULL)
    AND (recurrence_frequency IS NULL) = (recurrence_anchor_on IS NULL)
    AND (recurrence_frequency IS NULL OR due_on IS NOT NULL));
