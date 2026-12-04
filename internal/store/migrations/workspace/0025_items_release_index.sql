-- meadowboard:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS items_release ON items (release_id) WHERE release_id IS NOT NULL;
