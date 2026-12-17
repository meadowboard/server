-- Until when a notification is snoozed (snoozeNotifications); NULL when it
-- is not. The inbox leaves it out until then (specs/data-model.md).
-- Nullable with no default, so adding it does not rewrite the table.
ALTER TABLE notifications ADD COLUMN snoozed_until timestamptz;
