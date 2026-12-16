-- When a notification was archived (archiveNotifications); NULL while it is
-- in the inbox (specs/data-model.md). Nullable with no default, so adding it
-- does not rewrite the notifications table.
ALTER TABLE notifications ADD COLUMN archived_at timestamptz;
