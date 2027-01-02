-- Internal notes on requests (specs/requests.md, Notes): for the team
-- only, never shown to the contact.
CREATE TABLE request_notes (
    id                    uuid PRIMARY KEY,
    request_id            uuid NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
    author_actor_id       uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    body_md               text NOT NULL CHECK (char_length(body_md) BETWEEN 1 AND 50000),
    created_at            timestamptz NOT NULL
);

CREATE INDEX request_notes_request ON request_notes (request_id, created_at, id);
