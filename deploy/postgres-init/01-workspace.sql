-- The workspace database, next to the control plane (POSTGRES_DB). Runs
-- only when the data volume is empty.
CREATE DATABASE meadowboard_workspace OWNER meadowboard;
