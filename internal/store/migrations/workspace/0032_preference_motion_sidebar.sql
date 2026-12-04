-- Preferences (specs/preferences.md) gain the motion and sidebar keys.
ALTER TABLE preferences DROP CONSTRAINT preferences_key_check;
ALTER TABLE preferences ADD CONSTRAINT preferences_key_check
    CHECK (key IN ('theme', 'contrast', 'density', 'motion', 'sidebar', 'language'));
