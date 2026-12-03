# Authentication

Every request to `/v1` is made by an **actor** (a human, an agent or an app) and acts **on behalf of** an actor, often itself. Both are recorded on every change (see `specs/events.md`).

## Access tokens

- Agents and apps send `Authorization: Bearer <token>`.
- Tokens are opaque strings starting with `mbt_`. The server stores only their SHA-256 hash.
- A token has an actor, an optional on-behalf-of actor, scopes, an expiry, and optionally the OAuth client that obtained it.
- A missing, malformed, unknown, expired or revoked token gets `401` with a `problem.unauthorized` problem and `WWW-Authenticate: Bearer realm="meadowboard"`. So does a token whose actor is disabled. The response doesn't say which case applies.
- Issuing a token records `token.issued`. Revoking it records `token.revoked`. Neither event contains the token.
- `GET /v1/me` returns the token's actor, the actor it acts for, and its scopes.

## Scopes

The scopes are listed under `components.securitySchemes.oauth2` in `openapi/v1.yaml`. A token never carries a scope that was not granted:

- **Agents:** `agents.granted_scopes`, set by a workspace admin.
- **Apps:** `apps.granted_scopes`, approved at install time from the manifest.

`confidential:read` is only ever granted explicitly.

## Token endpoint

`POST /oauth/token` is served on the workspace host, outside `/v1`, as defined by OAuth 2.1:

- The request body is `application/x-www-form-urlencoded`. A parameter may not be repeated.
- Responses carry `Cache-Control: no-store`.
- Errors use the OAuth error format `{"error": "<code>"}` (RFC 6749 §5.2), not a problem document, because OAuth client libraries expect it.

### Client credentials (agents)

| Parameter | |
|---|---|
| `grant_type` | `client_credentials` |
| `client_id`, `client_secret` | The agent's OAuth client, created with `POST /v1/agents/{agentId}/client-secret` (which returns the secret once and revokes the previous client). They go in HTTP Basic or in the form, never both. Client secrets start with `mbcs_`. |
| `scope` | Optional, space-separated. Defaults to all scopes granted to the agent. |

The token acts for the agent, **on behalf of the agent's owner** (`agents.owner_actor_id`), and expires after one hour. The response is:

```json
{ "access_token": "mbt_…", "token_type": "Bearer", "expires_in": 3600, "scope": "items:propose items:read" }
```

`scope` lists the granted scopes sorted and deduplicated.

| Error | Status | When |
|---|---|---|
| `invalid_request` | 400 | Wrong content type, missing `grant_type`, a repeated parameter, or credentials in both Basic and the form |
| `unsupported_grant_type` | 400 | Any grant other than `client_credentials` |
| `invalid_client` | 401 | Unknown or revoked client, wrong secret, or the agent or its owner is disabled |
| `unauthorized_client` | 400 | The client belongs to an actor that is not an agent |
| `invalid_scope` | 400 | A requested scope is not granted to the agent |

### Authorization code with PKCE (apps)

Not specified yet.

## Humans

Humans sign in with email codes, passkeys or OIDC, and use the `mb_session` cookie. Not specified yet.
