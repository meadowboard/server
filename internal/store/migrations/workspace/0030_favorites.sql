-- Favourites (specs/favorites.md): each person's ordered list of pinned
-- projects, teams, views, cycles and releases. Targets are not foreign
-- keys, since they live in several tables; reads leave out targets that
-- are gone or hidden.
CREATE TABLE favorites (
    actor_id   uuid NOT NULL REFERENCES actors (id),
    position   integer NOT NULL CHECK (position >= 0),
    kind       text NOT NULL CHECK (kind IN ('project', 'team', 'view', 'cycle', 'release')),
    target_id  uuid NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (actor_id, position),
    UNIQUE (actor_id, kind, target_id)
);
