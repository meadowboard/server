-- OIDC sign-in (specs/auth.md, OIDC).

-- The name people pick a provider by on the sign-in page.
ALTER TABLE oidc_providers ADD COLUMN name text NOT NULL DEFAULT '';

-- An OIDC sign-in in progress: the PKCE verifier, nonce and where to
-- return, valid for 10 minutes and one use. Linking a provider to an
-- account also names the account and its session.
ALTER TABLE auth_challenges DROP CONSTRAINT auth_challenges_kind_check;
ALTER TABLE auth_challenges ADD CONSTRAINT auth_challenges_kind_check
    CHECK (kind IN ('passkey_assertion', 'passkey_registration', 'oidc'));
ALTER TABLE auth_challenges DROP CONSTRAINT auth_challenges_check;
ALTER TABLE auth_challenges ADD CONSTRAINT auth_challenges_account_check
    CHECK (kind = 'oidc' OR (kind = 'passkey_registration') = (account_id IS NOT NULL));

-- Linking a provider is recorded with sign-ins and passkey changes.
ALTER TABLE account_audit DROP CONSTRAINT account_audit_kind_check;
ALTER TABLE account_audit ADD CONSTRAINT account_audit_kind_check
    CHECK (kind IN ('sign_in', 'sign_out', 'passkey_added', 'passkey_removed', 'oidc_linked'));
