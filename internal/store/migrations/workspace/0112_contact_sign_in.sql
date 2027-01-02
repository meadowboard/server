-- Contacts sign in on support pages with emailed codes (specs/support-pages.md).
-- Codes and sessions belong to an address, not to a contact, because the
-- contact is created only with its first request. Neither is an event.
CREATE TABLE contact_email_codes (
    id           uuid PRIMARY KEY,
    email        text NOT NULL CHECK (email = lower(email)),
    code_hash    bytea NOT NULL,
    attempts     integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz
);

CREATE INDEX contact_email_codes_email ON contact_email_codes (email, created_at);
CREATE INDEX contact_email_codes_created ON contact_email_codes (created_at);

CREATE TABLE contact_sessions (
    id           uuid PRIMARY KEY,
    email        text NOT NULL CHECK (email = lower(email)),
    token_hash   bytea NOT NULL UNIQUE,
    created_at   timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL
);

CREATE INDEX contact_sessions_expires ON contact_sessions (expires_at);
CREATE INDEX contact_sessions_last_seen ON contact_sessions (last_seen_at);
