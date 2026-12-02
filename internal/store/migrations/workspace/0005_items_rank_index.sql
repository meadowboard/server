-- meadowboard:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS items_project_rank ON items (project_id, rank, number);
