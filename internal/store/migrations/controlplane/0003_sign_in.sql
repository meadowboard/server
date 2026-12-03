-- Sign-in with email codes, and sessions per workspace (specs/auth.md,
-- Humans). The sessions table has not been used before, so its new
-- columns are only ever empty for rows that don't exist.
ALTER TABLE sessions ADD COLUMN workspace_id uuid REFERENCES workspaces (id) ON DELETE CASCADE;
ALTER TABLE sessions ADD COLUMN credential_kind text CHECK (credential_kind IN ('email_code', 'passkey', 'oidc'));
ALTER TABLE sessions ADD COLUMN last_seen_at timestamptz;

-- Only a hash of each code is stored. A new code for the same address and
-- workspace replaces the previous one.
CREATE TABLE email_codes (
    id           uuid PRIMARY KEY,
    email        citext NOT NULL,
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    code_hash    bytea NOT NULL,
    attempts     integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz
);

CREATE INDEX email_codes_email ON email_codes (email, created_at);

-- Sign-ins and sign-outs, kept here because accounts span workspaces.
CREATE TABLE account_audit (
    id           uuid PRIMARY KEY,
    account_id   uuid NOT NULL REFERENCES accounts (id) ON DELETE CASCADE,
    workspace_id uuid REFERENCES workspaces (id) ON DELETE SET NULL,
    kind         text NOT NULL CHECK (kind IN ('sign_in', 'sign_out')),
    method       text CHECK (method IN ('email_code', 'passkey', 'oidc')),
    session_id   uuid,
    created_at   timestamptz NOT NULL
);

CREATE INDEX account_audit_account ON account_audit (account_id, created_at);
