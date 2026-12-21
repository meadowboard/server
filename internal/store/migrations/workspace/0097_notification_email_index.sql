-- meadowboard:no-transaction
-- Indexes the notifications not yet considered for email, for the
-- notification mailer (specs/notifications.md, Email delivery).
CREATE INDEX CONCURRENTLY IF NOT EXISTS notifications_email_pending_idx ON notifications (created_at) WHERE email_checked_at IS NULL;
