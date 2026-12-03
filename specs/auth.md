# Authentication

Every request to `/v1` is made by an **actor** (a human, an agent or an app) and acts **on behalf of** an actor, often itself. Both are recorded on every change (see `specs/events.md`).

## Access tokens

- Agents and apps send `Authorization: Bearer <token>`.
- Tokens are opaque strings starting with `mbt_`. The server stores only their SHA-256 hash.
- A token has an actor, an optional on-behalf-of actor, scopes, an expiry, and optionally the OAuth client that obtained it.
- A malformed, unknown, expired or revoked token gets `401` with a `problem.unauthorized` problem and `WWW-Authenticate: Bearer realm="meadowboard"`. So does a token whose actor or principal is disabled, or whose principal is a human who is no longer a member of the workspace. The response doesn't say which case applies.
- A request with no credentials at all, to an operation that allows anonymous reads, is served as the anonymous viewer (`specs/permissions.md`). Without credentials, every other operation gets the same `401`.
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
| `invalid_client` | 401 | Unknown or revoked client, wrong secret, the agent or its owner is disabled, or the owner is no longer a member of the workspace |
| `unauthorized_client` | 400 | The client belongs to an actor that is not an agent |
| `invalid_scope` | 400 | A requested scope is not granted to the agent |

### Authorization code with PKCE (apps)

Not specified yet.

## Humans

Status: draft for maintainer review.

Humans sign in on a workspace host with an email code, a passkey or an OIDC provider. Signing in creates a **session**, carried in the `mb_session` cookie. A session belongs to one account and one workspace. Every sign-in endpoint below is under `/v1/auth/`, needs no credentials, and is rate limited per client IP address like other requests without credentials (`429` with `auth.rate_limited`). A successful sign-in answers `200` with the same body as `GET /v1/me`.

Only an account that is a member of the workspace (`workspace_members`), or that has a pending invitation to it, can complete a sign-in. Invitations are specified separately. Accepting one creates the account if needed and adds the membership.

### Email codes

1. `POST /v1/auth/email-code` with `{ "email": "…" }`. The server always answers `202` with an empty body, whether or not the address belongs to anyone, so the endpoint can't be used to find accounts. It sends a code only when the address belongs to a member of the workspace or has a pending invitation to it.
2. `POST /v1/auth/email-code/verify` with `{ "email": "…", "code": "…" }` signs in.

- A code is 8 characters from the Crockford base32 alphabet (`0-9`, `A-Z` without `I`, `L`, `O`, `U`), shown in the email as two groups of four. Input is matched ignoring case, spaces and hyphens, and `I`/`L` are read as `1`, `O` as `0`.
- A code is valid for 10 minutes, for one sign-in, and for at most 5 wrong guesses. Requesting a new code invalidates the previous one. The server stores only a hash.
- At most 5 codes are sent per address per hour. Requests over that limit still get `202`, and no email is sent.
- A wrong, used, expired or exhausted code gets `400` with `auth.code_invalid`, and the response never says which case applies.
- The email is localised in the account's locale, or the request's `Accept-Language` for an invitation (`email.sign_in_code.*` in `locales/`).

### Passkeys

Passkeys are WebAuthn discoverable credentials with user verification required, so sign-in needs no email address.

- The relying party id is `MB_BASE_DOMAIN` when it is set, so one passkey works on every workspace of the deployment, and otherwise the request's host.
- `POST /v1/auth/passkey/options` returns `{ challenge_id, options }`, where `options` is a `PublicKeyCredentialRequestOptionsJSON` (WebAuthn Level 3) with an empty `allowCredentials`. The challenge is valid for 5 minutes and one use.
- `POST /v1/auth/passkey/verify` with `{ challenge_id, credential }`, where `credential` is the `AuthenticationResponseJSON`, signs in. The server checks the challenge, origin, relying party id hash, user verification flag, signature and signature counter. Any failure gets `400` with `auth.passkey_invalid`.

A signed-in person manages their passkeys under `/v1/me/passkeys`: `POST /v1/me/passkeys/options` returns `PublicKeyCredentialCreationOptionsJSON` (resident key required, user verification required, and the account's existing passkeys in `excludeCredentials`), `POST /v1/me/passkeys` registers one with a name, `GET` lists them and `DELETE /v1/me/passkeys/{passkeyId}` removes one. Adding or removing a passkey needs a session that signed in within the last 10 minutes, otherwise `403` with `auth.reauthentication_required`. An account can't remove its last way to sign in, which gets `422` with `auth.last_credential`. Email codes always count as a way to sign in.

### OIDC

`GET /v1/auth/oidc/providers` lists the providers a person can use on this workspace (deployment-wide ones and the workspace's own), as `{ id, name }`. Sign-in is the authorization code flow with PKCE (`S256`), `state` and `nonce`:

1. `GET /v1/auth/oidc/{providerId}/start?return_to=<path>` redirects to the provider. `return_to` must be a path on the same host. Anything else is replaced with `/`.
2. The provider redirects to `GET /v1/auth/oidc/callback`, which checks `state`, exchanges the code, validates the ID token (issuer, audience, expiry, `nonce`, signature from the provider's JWKS) and redirects to `return_to`. On failure it redirects to `/sign-in?error=<reason_key>` instead.

An account is found by the provider and the token's `sub`, never by email alone:

- A known `sub` signs in to its account.
- An unknown `sub` while the person is already signed in, after `start?link=true`, adds the provider to that account.
- An unknown `sub` with `email_verified: true` and an email that matches a pending invitation, when no account has that email yet, creates the account and accepts the invitation.
- Otherwise the sign-in fails with `auth.oidc_account_exists` (an account has that email, so the person must sign in another way and link the provider) or `auth.oidc_not_invited`.

Matching by email would let anyone who controls a provider take over accounts, because providers are configured per workspace.

### Sessions

- The session token is an opaque string starting with `mbs_`. The server stores only its SHA-256 hash.
- The cookie is `mb_session`, with `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/` and no `Domain`, so it is sent only to the workspace host that set it.
- A session expires after 30 days without use, and after 90 days in any case. Every sign-in creates a new session and replaces any `mb_session` cookie the request carried.
- `POST /v1/auth/sign-out` ends the current session and clears the cookie. `GET /v1/me/sessions` lists the person's sessions on this workspace, and `DELETE /v1/me/sessions/{sessionId}` ends one.
- Disabling a human's actor, or removing them from the workspace, ends all their sessions there.
- **Cross-site requests.** A request authenticated by the session cookie with a method other than `GET`, `HEAD` or `OPTIONS` must carry an `Origin` header equal to the workspace's origin. Otherwise it gets `403` with `problem.forbidden`. Requests with a bearer token are not affected.

Sign-ins, sign-outs and passkey or OIDC changes are recorded in the control plane's `account_audit` table, because accounts span workspaces. Nothing about them is written to a workspace's event log.
