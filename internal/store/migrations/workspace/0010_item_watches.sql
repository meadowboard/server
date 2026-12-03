-- Who watches an item (specs/notifications.md, Watching). A row is added
-- automatically when a person creates an item, is assigned to it, comments
-- on it or is mentioned in it (explicit = false), and set by watchItem and
-- unwatchItem (explicit = true). An explicit choice is never overwritten by
-- the automatic rules. Only humans watch items.
CREATE TABLE item_watches (
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    actor_id   uuid NOT NULL REFERENCES actors (id),
    watching   boolean NOT NULL,
    explicit   boolean NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (item_id, actor_id),
    CHECK (watching OR explicit)
);

CREATE INDEX item_watches_actor ON item_watches (actor_id);

-- Events delivered to one person only, such as item.watch_changed: the
-- event's visibility_scope is 'person' and audience_actor_id names them.
ALTER TABLE events ADD COLUMN audience_actor_id uuid REFERENCES actors (id);
-- NOT VALID skips scanning existing events, none of which has an audience.
ALTER TABLE events ADD CONSTRAINT events_audience
    CHECK ((coalesce(visibility_scope, '') = 'person') = (audience_actor_id IS NOT NULL)) NOT VALID;
