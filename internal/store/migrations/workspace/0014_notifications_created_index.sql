-- meadowboard:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS notifications_created ON notifications (created_at);
