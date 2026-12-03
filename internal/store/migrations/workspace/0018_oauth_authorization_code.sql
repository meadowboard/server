-- The authorization code flow (specs/auth.md, Authorization code with
-- PKCE): registered public clients, the requests a person approves or
-- denies, and the grants an approval creates.

-- Registered clients have no actor and no secret until a person approves
-- them; agent and app clients keep both.
ALTER TABLE oauth_clients ADD COLUMN kind text NOT NULL DEFAULT 'agent' CHECK (kind IN ('agent', 'app', 'registered'));
ALTER TABLE oauth_clients ADD COLUMN name text;
ALTER TABLE oauth_clients ADD COLUMN redirect_uris text[] NOT NULL DEFAULT '{}';
ALTER TABLE oauth_clients ADD COLUMN last_used_at timestamptz;
ALTER TABLE oauth_clients ALTER COLUMN actor_id DROP NOT NULL;
ALTER TABLE oauth_clients ALTER COLUMN secret_hash DROP NOT NULL;
ALTER TABLE oauth_clients ADD CONSTRAINT oauth_clients_kind_fields CHECK (
    (kind = 'registered') = (actor_id IS NULL)
    AND (kind = 'registered') = (secret_hash IS NULL)
    AND (kind <> 'registered' OR (name IS NOT NULL AND cardinality(redirect_uris) > 0)));

-- A person's approval of a client. client is an oauth_clients id or the
-- URL of a client ID metadata document. Only hashes of refresh tokens are
-- stored.
CREATE TABLE oauth_grants (
    id                    uuid PRIMARY KEY,
    client                text NOT NULL CHECK (client <> '' AND char_length(client) <= 2048),
    actor_id              uuid NOT NULL REFERENCES actors (id),
    on_behalf_of_actor_id uuid NOT NULL REFERENCES actors (id),
    scopes                text[] NOT NULL,
    resource              text NOT NULL,
    refresh_token_hash    bytea UNIQUE,
    refresh_family_id     uuid,
    refresh_expires_at    timestamptz,
    created_at            timestamptz NOT NULL,
    last_used_at          timestamptz,
    revoked_at            timestamptz
);

CREATE INDEX oauth_grants_person ON oauth_grants (on_behalf_of_actor_id, created_at);
CREATE INDEX oauth_grants_actor ON oauth_grants (actor_id);

-- Authorization requests, valid for 10 minutes, and the code an approval
-- issues, valid for 60 seconds and one use.
CREATE TABLE oauth_requests (
    id               uuid PRIMARY KEY,
    client           text NOT NULL CHECK (client <> '' AND char_length(client) <= 2048),
    redirect_uri     text NOT NULL CHECK (redirect_uri <> '' AND char_length(redirect_uri) <= 2048),
    code_challenge   text NOT NULL,
    state            text,
    scopes           text[] NOT NULL,
    resource         text NOT NULL,
    created_at       timestamptz NOT NULL,
    expires_at       timestamptz NOT NULL,
    decided_at       timestamptz,
    decided_by_actor_id uuid REFERENCES actors (id),
    grant_id         uuid REFERENCES oauth_grants (id),
    code_hash        bytea UNIQUE,
    code_expires_at  timestamptz,
    code_used_at     timestamptz,
    CHECK ((code_hash IS NULL) = (grant_id IS NULL))
);

CREATE INDEX oauth_requests_expires_at ON oauth_requests (expires_at);

-- Tokens issued from a grant, so revoking the grant revokes them.
ALTER TABLE tokens ADD COLUMN grant_id uuid REFERENCES oauth_grants (id);
ALTER TABLE tokens ADD COLUMN resource text;
CREATE INDEX tokens_grant ON tokens (grant_id) WHERE grant_id IS NOT NULL;
