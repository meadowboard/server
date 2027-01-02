-- Held submissions (specs/requests.md, Held submissions): what would have
-- become a request or a message but waits for a person to let it in. Kept
-- outside the event log, so spam leaves no permanent trace.
ALTER TABLE contacts ADD COLUMN trusted boolean NOT NULL DEFAULT false;
ALTER TABLE contacts ADD COLUMN blocked boolean NOT NULL DEFAULT false;

CREATE TABLE held_submissions (
    id                   uuid PRIMARY KEY,
    request_id           uuid NOT NULL,
    intake_id            uuid NOT NULL REFERENCES intakes (id) ON DELETE CASCADE,
    new_request          boolean NOT NULL,
    email                text NOT NULL CHECK (email = lower(email)),
    display_name         text NOT NULL,
    locale               text NOT NULL,
    subject              text NOT NULL,
    body_md              text NOT NULL CHECK (char_length(body_md) BETWEEN 1 AND 50000),
    channel              text NOT NULL CHECK (channel IN ('email', 'form', 'mcp', 'api')),
    reason               text NOT NULL CHECK (reason IN ('unauthenticated', 'limit')),
    submitted_by         uuid NOT NULL REFERENCES actors (id),
    received_at          timestamptz NOT NULL,
    expires_at           timestamptz,
    CHECK (new_request OR subject = '')
);

CREATE INDEX held_submissions_intake ON held_submissions (intake_id, received_at DESC, id DESC);
CREATE INDEX held_submissions_email ON held_submissions (email, received_at);
CREATE INDEX held_submissions_expires ON held_submissions (expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX request_messages_in ON request_messages (author_actor_id, created_at) WHERE direction = 'in';
