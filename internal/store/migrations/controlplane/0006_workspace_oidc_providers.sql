-- A workspace's own OIDC providers (specs/auth.md, Workspace providers).
-- They live in oidc_providers with their workspace_id. client_secret_ref
-- holds the secret sealed with MB_SECRET_KEY, or 'none' for a public
-- client; deployment-wide providers keep 'config'.

CREATE INDEX oidc_providers_workspace ON oidc_providers (workspace_id) WHERE workspace_id IS NOT NULL;

-- Changes to a workspace's providers, written in the transaction that
-- makes them. The secret is never recorded.
CREATE TABLE oidc_provider_audit (
    id              uuid PRIMARY KEY,
    workspace_id    uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    provider_id     uuid NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('added', 'updated', 'removed')),
    actor_id        uuid NOT NULL,
    on_behalf_of_id uuid,
    name            text NOT NULL,
    issuer          text NOT NULL,
    client_id       text NOT NULL,
    secret_changed  boolean NOT NULL,
    created_at      timestamptz NOT NULL
);

CREATE INDEX oidc_provider_audit_workspace ON oidc_provider_audit (workspace_id, created_at);
