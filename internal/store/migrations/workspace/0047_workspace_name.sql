-- What people call the workspace; NULL until someone names it
-- (specs/config.md, Settings). The control-plane workspaces.name is a
-- separate operator label.
ALTER TABLE workspace_settings ADD COLUMN name text CHECK (name <> '');
