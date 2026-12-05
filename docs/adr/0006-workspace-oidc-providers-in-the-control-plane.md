# 6. Workspace OIDC providers in the control plane

Status: accepted

## Context

A workspace can add its own OIDC providers (`specs/auth.md`, Workspace providers). Workspace data normally lives in the workspace's own database (tenancy rule 9), and every write is recorded in that database's event log in the same transaction (rule 5).

A provider is needed before anyone is signed in. The sign-in page lists the providers for the host, and the OIDC callback has to find the provider and its client secret for a `state` it has not yet tied to a session. Accounts and their OIDC links (`account_credentials`) already live in the control plane, because an account spans workspaces, and they reference `oidc_providers` there, which already had a `workspace_id` column for this.

## Decision

- A workspace's providers are rows of the control plane's `oidc_providers` table with their `workspace_id`, next to the deployment-wide ones. Sign-in reads them without opening the workspace's database, and a link to a provider is removed with it by the existing foreign key.
- The client secret is sealed with `MB_SECRET_KEY` (AES-256-GCM), with a purpose that names the workspace and the provider, so a sealed secret copied to another row can't be opened.
- Changes are written to the control plane's `oidc_provider_audit` table in the same transaction as the change: actor, `on_behalf_of`, the new name, issuer and client id, and whether the secret changed, never the secret. This follows `account_audit`, which records sign-ins and credential changes in the control plane for the same reason. Nothing is written to the workspace's event log, because that would need a transaction across two databases.
- Everything that only matters after sign-in, such as roles, stays in the workspace's database.

## Consequences

- No query spans workspaces: every read and write of a workspace's providers is filtered by its `workspace_id`, and the API checks that a provider belongs to the workspace of the request before using or changing it.
- A workspace's provider changes don't appear in its event stream or webhooks. If admins need them there later, the control plane can relay audit rows to the workspace's outbox with the audit id as the idempotency key.
- Losing or changing `MB_SECRET_KEY` makes confidential clients fail to sign in until an admin enters the secret again, as for model provider keys.
