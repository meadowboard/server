-- Workspace-wide settings (specs/config.md): one row per workspace
-- database. config_version counts the changes to the workspace's
-- configuration, so a change prepared against one version can tell that
-- someone else changed the configuration since.
CREATE TABLE workspace_settings (
    singleton      boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    config_version bigint NOT NULL DEFAULT 0 CHECK (config_version >= 0),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

INSERT INTO workspace_settings (singleton) VALUES (true);
