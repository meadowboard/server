-- Requests (specs/requests.md): what people outside the workspace send
-- through an intake, with the conversation with them.

-- A contact is an actor too, so the event log can name them, but never a
-- member of the workspace.
ALTER TABLE actors DROP CONSTRAINT actors_kind_check;
ALTER TABLE actors ADD CONSTRAINT actors_kind_check CHECK (kind IN ('human', 'agent', 'app', 'contact'));

CREATE TABLE contacts (
    actor_id   uuid PRIMARY KEY REFERENCES actors (id),
    email      text NOT NULL UNIQUE CHECK (email = lower(email) AND char_length(email) BETWEEN 3 AND 320),
    locale     text NOT NULL CHECK (char_length(locale) BETWEEN 2 AND 35),
    created_at timestamptz NOT NULL
);

-- The workspace-wide request number sequence: one row, taken under its
-- row lock so numbers have no gaps.
CREATE TABLE request_numbers (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    next     bigint NOT NULL CHECK (next >= 1)
);
INSERT INTO request_numbers (next) VALUES (1);

CREATE TABLE requests (
    id                uuid PRIMARY KEY,
    number            bigint NOT NULL UNIQUE CHECK (number >= 1),
    intake_id         uuid NOT NULL REFERENCES intakes (id),
    subject           text NOT NULL CHECK (char_length(subject) BETWEEN 1 AND 200),
    contact_actor_id  uuid NOT NULL REFERENCES contacts (actor_id),
    channel           text NOT NULL CHECK (channel IN ('email', 'form', 'mcp', 'api')),
    state             text NOT NULL CHECK (state IN ('new', 'open', 'waiting', 'closed')),
    assignee_actor_id uuid REFERENCES actors (id),
    received_at       timestamptz NOT NULL,
    last_message_at   timestamptz NOT NULL,
    closed_at         timestamptz,
    created_by        uuid NOT NULL REFERENCES actors (id),
    created_at        timestamptz NOT NULL,
    updated_at        timestamptz NOT NULL,
    version           bigint NOT NULL DEFAULT 1
);

CREATE INDEX requests_intake ON requests (intake_id, received_at DESC, id DESC);
CREATE INDEX requests_received ON requests (received_at DESC, id DESC);
CREATE INDEX requests_contact ON requests (contact_actor_id);
CREATE INDEX requests_assignee ON requests (assignee_actor_id) WHERE assignee_actor_id IS NOT NULL;

CREATE TABLE request_messages (
    id                    uuid PRIMARY KEY,
    request_id            uuid NOT NULL REFERENCES requests (id) ON DELETE CASCADE,
    direction             text NOT NULL CHECK (direction IN ('in', 'out')),
    author_actor_id       uuid NOT NULL REFERENCES actors (id),
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    body_md               text NOT NULL CHECK (char_length(body_md) BETWEEN 1 AND 50000),
    created_at            timestamptz NOT NULL
);

CREATE INDEX request_messages_request ON request_messages (request_id, created_at, id);
