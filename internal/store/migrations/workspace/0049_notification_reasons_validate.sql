-- meadowboard:no-transaction
-- Validates the widened reason checks without blocking reads or writes.
ALTER TABLE notifications VALIDATE CONSTRAINT notifications_reason_check;
ALTER TABLE notification_preferences VALIDATE CONSTRAINT notification_preferences_reason_check;
