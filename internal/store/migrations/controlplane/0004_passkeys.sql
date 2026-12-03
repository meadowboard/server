-- Passkeys (specs/auth.md, Passkeys).

-- The WebAuthn user handle: 32 random bytes, created when the account
-- registers its first passkey. It identifies the account in a passkey
-- without revealing anything about it.
ALTER TABLE accounts ADD COLUMN webauthn_user_handle bytea UNIQUE;

-- A passkey keeps its name and the full credential record (flags,
-- transports, attestation) as JSON, so that later sign-ins can check it.
ALTER TABLE account_credentials ADD COLUMN name text;
ALTER TABLE account_credentials ADD COLUMN passkey_record bytea;
ALTER TABLE account_credentials ADD CONSTRAINT account_credentials_passkey_fields
    CHECK (kind <> 'passkey' OR (name IS NOT NULL AND char_length(name) BETWEEN 1 AND 100 AND passkey_record IS NOT NULL));

-- WebAuthn ceremonies in progress, valid for 5 minutes and one use. state
-- is the server's side of the ceremony (the challenge and what it
-- expects), never a secret of the person's.
CREATE TABLE auth_challenges (
    id           uuid PRIMARY KEY,
    kind         text NOT NULL CHECK (kind IN ('passkey_assertion', 'passkey_registration')),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    account_id   uuid REFERENCES accounts (id) ON DELETE CASCADE,
    session_id   uuid,
    state        bytea NOT NULL,
    created_at   timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL,
    used_at      timestamptz,
    CHECK ((kind = 'passkey_registration') = (account_id IS NOT NULL))
);

CREATE INDEX auth_challenges_expires_at ON auth_challenges (expires_at);

-- Adding and removing passkeys is recorded with sign-ins and sign-outs.
ALTER TABLE account_audit DROP CONSTRAINT account_audit_kind_check;
ALTER TABLE account_audit ADD CONSTRAINT account_audit_kind_check
    CHECK (kind IN ('sign_in', 'sign_out', 'passkey_added', 'passkey_removed'));
ALTER TABLE account_audit ADD COLUMN credential_id uuid;
