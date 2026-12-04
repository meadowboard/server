-- meadowboard:no-transaction
CREATE INDEX CONCURRENTLY IF NOT EXISTS projects_team ON projects (team_id) WHERE team_id IS NOT NULL;
