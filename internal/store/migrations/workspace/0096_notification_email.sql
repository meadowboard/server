-- Notification emails (specs/notifications.md, Email delivery).
-- notification_preferences.email is the person's choice per reason, null
-- for the default. notifications.email_checked_at is when the server
-- considered a notification for email; existing notifications count as
-- considered, so an upgrade never emails old ones.
ALTER TABLE notification_preferences ADD COLUMN email boolean;
ALTER TABLE notifications ADD COLUMN email_checked_at timestamptz DEFAULT '1970-01-01T00:00:00Z';
ALTER TABLE notifications ALTER COLUMN email_checked_at DROP DEFAULT;
