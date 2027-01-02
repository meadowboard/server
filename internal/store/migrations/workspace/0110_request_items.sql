-- Links from requests to the items that track their work
-- (specs/requests.md, Items). Deleting the item removes its links.
CREATE TABLE request_items (
    request_id uuid NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
    item_id    uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    linked_by  uuid NOT NULL REFERENCES actors (id),
    created_at timestamptz NOT NULL,
    PRIMARY KEY (request_id, item_id)
);

CREATE INDEX request_items_item ON request_items (item_id);
