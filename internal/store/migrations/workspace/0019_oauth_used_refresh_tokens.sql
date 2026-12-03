-- Refresh tokens that were replaced by a newer one. Presenting one again
-- revokes its grant (specs/auth.md, Tokens). Only hashes are stored.
CREATE TABLE oauth_used_refresh_tokens (
    token_hash bytea PRIMARY KEY,
    grant_id   uuid NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    used_at    timestamptz NOT NULL
);

CREATE INDEX oauth_used_refresh_tokens_used_at ON oauth_used_refresh_tokens (used_at);
