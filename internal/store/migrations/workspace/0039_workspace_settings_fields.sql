-- Workspace-wide settings an owner or admin chooses (specs/config.md,
-- Settings).
ALTER TABLE workspace_settings ADD COLUMN default_locale text NOT NULL DEFAULT 'en';
ALTER TABLE workspace_settings ADD COLUMN timezone text NOT NULL DEFAULT 'UTC';
ALTER TABLE workspace_settings ADD COLUMN week_starts_on text NOT NULL DEFAULT 'monday'
    CHECK (week_starts_on IN ('monday', 'sunday', 'saturday'));
ALTER TABLE workspace_settings ADD COLUMN version bigint NOT NULL DEFAULT 1;
