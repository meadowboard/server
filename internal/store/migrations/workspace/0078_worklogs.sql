-- Worklogs (specs/data-model.md): time people and agents spent on an
-- item, each entry a number of minutes on a day.
CREATE TABLE worklogs (
    id                    uuid PRIMARY KEY,
    item_id               uuid NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    minutes               integer NOT NULL CHECK (minutes BETWEEN 1 AND 1440),
    spent_on              date NOT NULL,
    note                  text NOT NULL CHECK (char_length(note) <= 2000),
    created_at            timestamptz NOT NULL
);

CREATE INDEX worklogs_item ON worklogs (item_id, spent_on DESC, created_at DESC, id DESC);
