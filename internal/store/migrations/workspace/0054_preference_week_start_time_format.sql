-- Preferences (specs/preferences.md) gain the week_start and time_format keys.
ALTER TABLE preferences DROP CONSTRAINT preferences_key_check;
ALTER TABLE preferences ADD CONSTRAINT preferences_key_check
    CHECK (key IN ('theme', 'contrast', 'density', 'motion', 'sidebar', 'language', 'week_start', 'time_format'));
