-- meadowboard:no-transaction
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS agents_owner_builtin ON agents (owner_actor_id, builtin) WHERE builtin IS NOT NULL;
