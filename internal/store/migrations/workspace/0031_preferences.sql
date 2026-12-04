-- Preferences (specs/preferences.md): how each person likes the client to
-- look and read. A key that is not stored is at its default, system.
CREATE TABLE preferences (
    actor_id   uuid NOT NULL REFERENCES actors (id),
    key        text NOT NULL CHECK (key IN ('theme', 'contrast', 'density', 'language')),
    value      text NOT NULL CHECK (value <> 'system' AND char_length(value) BETWEEN 1 AND 35),
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (actor_id, key)
);
