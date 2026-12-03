-- meadowboard:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS mutation_results_created ON mutation_results (created_at);
