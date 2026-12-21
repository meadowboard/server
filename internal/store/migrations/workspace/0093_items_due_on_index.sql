-- meadowboard:no-transaction
-- Indexes open items' due days for the due-date reminder writer
-- (specs/notifications.md, Due dates), without blocking writes.
CREATE INDEX CONCURRENTLY IF NOT EXISTS items_due_on_idx ON items (due_on) WHERE due_on IS NOT NULL AND archived_at IS NULL;
