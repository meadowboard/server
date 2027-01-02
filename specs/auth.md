# Authentication

Every request to `/v1` is made by an **actor** (a human, an agent or an app) and acts **on behalf of** an actor, often itself. Both are recorded on every change (see `specs/events.md`).

## Access tokens

- Agents and apps send `Authorization: Bearer <token>`.
- Tokens are opaque strings starting with `mbt_`. The server stores only their SHA-256 hash.
- A token has an actor, an optional on-behalf-of actor, scopes, an expiry, and optionally the OAuth client that obtained it.
- A malformed, unknown, expired or revoked token gets `401` with a `problem.unauthorized` problem and `WWW-Authenticate: Bearer realm="meadowboard"` with `resource_metadata` (see Discovery). So does a token whose actor or principal is disabled, or whose principal is a human who is no longer a member of the workspace. The response doesn't say which case applies.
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

### Client credentials (agents and apps)

| Parameter | |
|---|---|
| `grant_type` | `client_credentials` |
| `client_id`, `client_secret` | The agent's OAuth client, created with `POST /v1/agents/{agentId}/client-secret` (which returns the secret once and revokes the previous client), or an installed app's client, returned once by `installApp`. They go in HTTP Basic or in the form, never both. Client secrets start with `mbcs_`. |
| `scope` | Optional, space-separated. Defaults to all scopes granted to the agent or app. |

An agent's token acts for the agent, **on behalf of the agent's owner** (`agents.owner_actor_id`). An agent never acts for itself. An app's token acts for **the app itself**, with no `on_behalf_of`, at most with `apps.granted_scopes`; an app acting for a person uses the authorization code flow below. Tokens expire after one hour. The response is:

```json
{ "access_token": "mbt_…", "token_type": "Bearer", "expires_in": 3600, "scope": "items:propose items:read" }
```

`scope` lists the granted scopes sorted and deduplicated.

| Error | Status | When |
|---|---|---|
| `invalid_request` | 400 | Wrong content type, missing `grant_type`, a repeated parameter, or credentials in both Basic and the form |
| `unsupported_grant_type` | 400 | A grant the server doesn't support (`client_credentials`, `authorization_code` and `refresh_token` are supported) |
| `invalid_client` | 401 | Unknown or revoked client, wrong secret, the agent or its owner is disabled, or the owner is no longer a member of the workspace |
| `unauthorized_client` | 400 | The client belongs to an actor that is neither an agent nor an app |
| `invalid_scope` | 400 | A requested scope is not granted to the agent or app |

An app also gets a short-lived token with each call of a tool that acts for its caller. It isn't issued by the token endpoint; see `specs/app-manifest.md` (Acting for the caller).

### Authorization code with PKCE (apps and MCP clients)

Status: draft for maintainer review.

A person lets a client act for them with the authorization code flow of OAuth 2.1. This is how MCP clients (for example a desktop assistant connecting to `/mcp`) and apps acting on a user's behalf get tokens.

**Who the token acts as.** A token always has an agent or app as its actor and the consenting human as `on_behalf_of`:

- For an **app**, the actor is the installed app. The scopes are at most the app's `granted_scopes`, and approving takes neither `agent_id` nor `new_agent` (`400` with `problem.bad_request`).
- For any other client, the person picks one of their own agents (never a built-in one, such as their setup assistant or Automations agent) on the consent screen, or creates one there (`createAgent`, with the client's name). The actor is that agent. Its `autonomy_level` and `granted_scopes` apply as usual, so an MCP client can't do more than the agent the person chose.

**Clients.** A client is identified in one of three ways:

| Client | `client_id` | Authentication at the token endpoint |
|---|---|---|
| Installed app | The UUID returned by `installApp` | `client_secret_basic` with the secret returned once by `installApp` |
| Client ID metadata document | An `https` URL that serves the client's metadata as JSON (`client_name`, `redirect_uris`, optional `logo_uri`, `client_uri`) | None (public client) |
| Dynamically registered (RFC 7591) | The UUID returned by `POST /oauth/register` | None (public client). Only `token_endpoint_auth_method: none` is accepted |

**Registration** (`POST /oauth/register`, RFC 7591) takes JSON with `client_name` (1–100 characters, required) and `redirect_uris` (1–10, required). `token_endpoint_auth_method` must be `none` if present, `grant_types` may name only `authorization_code` and `refresh_token`, and `response_types` only `code`; other metadata is ignored. It answers `201` with `client_id`, `client_id_issued_at`, `client_name`, `redirect_uris`, `token_endpoint_auth_method`, `grant_types` and `response_types`, or `400` with `invalid_redirect_uri` or `invalid_client_metadata`. At most 10 registrations per minute come from one client IP address.

**Installed apps** use the authorization code flow when their manifest declares `redirect_uris` (`specs/app-manifest.md`). The `client_id` is the app's OAuth client id from `installApp`, and the redirect URIs are those of the installed manifest, so an app update that changes them takes effect at once. An app without `redirect_uris`, and an uninstalled app, is an invalid client. The consent page shows the app's manifest id as `name`, its `base_url` host as `client_host` and its `app_id`; the person picks no agent, because the app itself acts.

**Metadata documents.** A `client_id` that is an `https` URL with a path, and no user info, query, fragment or dot segments, names a client ID metadata document. The server fetches it with `GET` only over `https`, to a public address (no loopback, private, link-local, shared or unique local ranges, checked on the resolved address), without a proxy, following no redirects, with a 5-second timeout and a 5 KB limit. The answer must be `200` with a JSON media type, and the document's `client_id` must equal the URL. The client is then held to the rules of registration: `client_name` (1–100 characters), 1–10 valid `redirect_uris`, `token_endpoint_auth_method` `none` if present, and only the grant and response types above. A `logo_uri` is shown only if it uses `https`. A document that fails any check makes the client invalid (`oauth.client_invalid`). A document is cached for its `Cache-Control` `max-age`, at most 24 hours, for one hour without one, and not at all with `no-store` or `no-cache`. Dynamic registration is rate limited per client IP address, and a registered client that issues no token for 30 days is deleted.

**Redirect URIs** are compared exactly, with one exception from RFC 8252: a loopback URI `http://127.0.0.1:<port>/…` or `http://[::1]:<port>/…` matches any port. Every other redirect URI must use `https`, or a private-use scheme (`com.example.app:/…`) for native apps.

**The flow.**

1. The client sends the person to `GET /oauth/authorize` on the workspace host with `response_type=code`, `client_id`, `redirect_uri`, `code_challenge` and `code_challenge_method=S256` (required), `state`, optional `scope`, and `resource` (RFC 8707, required): `https://<workspace host>/v1` or `https://<workspace host>/mcp`.
2. The server validates the request. If a parameter is repeated, or the client or `redirect_uri` is invalid, it answers `400` with a problem (`oauth.request_invalid`, `oauth.client_invalid` or `oauth.redirect_uri_invalid`) and never redirects. Other errors are sent to the `redirect_uri` with `error`, `state` and `iss` (RFC 9207): `unsupported_response_type`, `invalid_request` (no S256 `code_challenge`, or a `state` over 1024 characters), `invalid_target` (RFC 8707: a `resource` other than the two above) and `invalid_scope`. Otherwise it stores the request and redirects the browser to the web client's consent page, `/authorize?request=<id>`.
3. The consent page, signed in with a session, reads the request with `GET /v1/oauth/requests/{requestId}`. It shows the client's name, for a metadata document its `client_id` host and logo, the redirect host and the requested scopes, and lets the person pick or create the agent. It then calls `POST /v1/oauth/requests/{requestId}/approve` or `/deny`. Both return the URL to send the browser to: the `redirect_uri` with `code`, `state` and `iss`, or with `error=access_denied`. A request is valid for 10 minutes and can be decided once; after that, or for anyone without a session, the three endpoints answer `404` with `oauth.request_not_found` (`401` without a session). Approving needs at least one of the requested scopes (`422` with `oauth.scopes_invalid`) and an active agent the person owns (`422` with `oauth.agent_invalid`). A new agent is created with `createAgent`, so its rules apply: a guest gets `403` with `permission.denied`. Expired requests are deleted a day after they expire, and registered clients that hold no grant or token 30 days after they were last used.
4. The client exchanges the code at `POST /oauth/token` with `grant_type=authorization_code`, `code`, `redirect_uri`, `code_verifier` and the same `resource`. A public client sends its `client_id` and no secret. A code is valid for 60 seconds and for one use. Using it a second time revokes every token issued from it. A failed attempt (wrong `code_verifier`, `redirect_uri`, `resource` or `client_id`) doesn't use up the code. An installed app authenticates with its client secret (`client_secret_basic`, or `client_id` and `client_secret` in the form) for this grant and for refreshing; a public client that sends a secret, or an app that sends none, gets `401` with `invalid_client`.

**Tokens.** The access token expires after one hour. Its audience is the workspace: it is accepted by `/v1` and `/mcp` on that workspace host and nowhere else, whichever of the two the `resource` named, because the MCP server calls `/v1` with the caller's token. The response also carries a refresh token (`mbr_…`, stored as a hash), valid for 30 days without use. Refreshing (`grant_type=refresh_token`) returns a new refresh token and invalidates the old one. Presenting an invalidated refresh token revokes the whole grant. Refreshing sends `client_id`, and may send `resource`, which must then be the grant's. `POST /oauth/revoke` (RFC 7009) takes `token` and the client's `client_id`: a refresh token revokes its grant, an access token from a grant revokes that token. It always answers `200`, and leaves tokens of other clients alone.

**Scopes and who can act.** Every token from a grant gets the approved scopes that the agent is still granted. For an app, they are the approved scopes the app is still granted. A code exchange or refresh fails with `invalid_grant` when the agent is disabled, the app is uninstalled, the person is disabled or no longer a member, or the person no longer owns the agent, and with `invalid_scope` when no approved scope is left.

**Grants.** Each approval creates a grant (client, agent or app, person, scopes). `GET /v1/me/connections` lists the person's grants on this workspace and `DELETE /v1/me/connections/{grantId}` revokes one with all its tokens. A grant also stops working when the agent is disabled, the app is uninstalled or the person is removed: its access tokens are rejected (see Access tokens) and refreshing fails. Signing out everywhere (`DELETE /v1/me/sessions`) revokes all of the person's grants on the workspace too. The list shows each grant's client, agent, scopes and when it was created and last refreshed; revoking someone else's grant, or one already revoked, gets `404` with `oauth.connection_not_found`. Issuing a token records `token.issued` and revoking it records `token.revoked`, as for client credentials.

### Discovery

- `GET /.well-known/oauth-authorization-server` (RFC 8414) on the workspace host describes the server: the `issuer` is `https://<workspace host>`, and it lists the authorize, token, revocation and registration endpoints, `code_challenge_methods_supported: ["S256"]`, `authorization_response_iss_parameter_supported: true`, `client_id_metadata_document_supported: true` and the scopes.
- `GET /.well-known/oauth-protected-resource/v1` and `/.well-known/oauth-protected-resource/mcp` (RFC 9728) name the resource and its authorization server.
- A `401` from `/v1` or `/mcp` carries `WWW-Authenticate: Bearer realm="meadowboard", resource_metadata="<that URL>"`, the URL for that resource, so MCP clients can discover how to sign in. `/mcp` adds `error="invalid_token"` when it rejected a token.

Errors at `/oauth/authorize` that can be sent back to the client, and errors at `/oauth/token`, use the OAuth error codes: `invalid_request`, `invalid_client`, `invalid_grant` (wrong, expired or used code, wrong `code_verifier`, `redirect_uri` or `resource`, or an invalid refresh token), `invalid_scope`, `invalid_target`, `access_denied`, `unsupported_response_type` and `unsupported_grant_type`.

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
- A server without `MB_SMTP_URL` sends no codes (`specs/operations.md`). An operator can then create a code for a member with `meadowboard sign-in-code` (`specs/operations.md`, Sign-in codes without a mail server); it is stored and checked exactly like an emailed one.
- A code for someone who is not a member signs them in only by accepting their pending invitation. If it was revoked or expired meanwhile, the code gets `auth.code_invalid`.

### Passkeys

Passkeys are WebAuthn discoverable credentials with user verification required, so sign-in needs no email address.

- The relying party id is `MB_BASE_DOMAIN` when it is set, so one passkey works on every workspace of the deployment, and otherwise the request's host.
- `POST /v1/auth/passkey/options` returns `{ challenge_id, options }`, where `options` is a `PublicKeyCredentialRequestOptionsJSON` (WebAuthn Level 3) with an empty `allowCredentials`. The challenge is valid for 5 minutes and one use.
- `POST /v1/auth/passkey/verify` with `{ challenge_id, credential }`, where `credential` is the `AuthenticationResponseJSON`, signs in. The server checks the challenge, origin, relying party id hash, user verification flag, signature and signature counter. Any failure gets `400` with `auth.passkey_invalid` A signature counter that didn't go up (when either counter is above zero) counts as a failure, because the passkey may have been copied. A challenge is used up by the first attempt, whether it succeeds or not.
- The passkey's user handle finds the account. It is 32 random bytes, created when the account registers its first passkey, and says nothing about the account.
- A passkey of an account that is not a member of the workspace signs in only by accepting the account's pending invitation, as an email code does.

A signed-in person manages their passkeys under `/v1/me/passkeys`: `POST /v1/me/passkeys/options` returns `PublicKeyCredentialCreationOptionsJSON` (resident key required, user verification required, and the account's existing passkeys in `excludeCredentials`), `POST /v1/me/passkeys` registers one with a name, `GET` lists them and `DELETE /v1/me/passkeys/{passkeyId}` removes one. Adding or removing a passkey needs a session that signed in within the last 10 minutes, otherwise `403` with `auth.reauthentication_required`. An account can't remove its last way to sign in, which gets `422` with `auth.last_credential`. Email codes always count as a way to sign in. Only a session can manage passkeys (`401` otherwise). Registration verifies the challenge (which must come from the same session), origin, relying party id hash and user verification flag, and accepts any attestation format without checking the attestation; any failure, or a passkey already registered, gets `400` with `auth.passkey_invalid`. The name is trimmed and has 1–100 characters. Removing another account's passkey gets `404`. Adding and removing a passkey is recorded in the account's audit log with sign-ins and sign-outs.

### OIDC

`GET /v1/auth/oidc/providers` lists the providers a person can use on this workspace (deployment-wide ones and the workspace's own), as `{ id, name }`, sorted by name. Deployment-wide providers are configured with `MB_OIDC_PROVIDERS` (`specs/operations.md`). A workspace's own providers are managed through the API (below) and can only be used on that workspace's host. Sign-in is the authorization code flow with PKCE (`S256`), `state` and `nonce`, asking for the scopes `openid email profile`:

1. `GET /v1/auth/oidc/{providerId}/start?return_to=<path>` redirects to the provider. `return_to` must be a path on the same host. Anything else is replaced with `/`. An unknown provider gets `404`. `link=true` needs a session (`401` otherwise). The redirect sets the `mb_oidc` cookie (`HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/v1/auth/oidc/callback`, 10 minutes), which ties the callback to this browser. The sign-in is valid for 10 minutes and one use. If the provider's discovery document can't be read, it redirects to `/sign-in?error=auth.oidc_failed`.
2. The provider redirects to `GET /v1/auth/oidc/callback`, which checks `state` and the `mb_oidc` cookie, exchanges the code with the PKCE verifier, validates the ID token (issuer, audience, expiry, `nonce`, signature from the provider's JWKS) and redirects to `return_to`, with a new session when signing in. On failure it redirects to `/sign-in?error=<reason_key>` instead: `auth.oidc_failed` for anything wrong with the flow or the token, or one of the reasons below. Both answers clear the `mb_oidc` cookie. `email_verified` counts as true when it is `true` or `"true"`.

An account is found by the provider and the token's `sub`, never by email alone:

- A known `sub` signs in to its account. If the account is not a member of the workspace, it signs in only by accepting a pending invitation for the account's email, like an email code.
- An unknown `sub` while the person is already signed in, after `start?link=true`, adds the provider to that account. The session that started the link must still be signed in when the callback arrives. A `sub` linked to another account fails with `auth.oidc_failed`; one linked to the same account changes nothing. Linking starts no new session and is recorded in the account's audit log.
- An unknown `sub` with `email_verified: true` and an email that matches a pending invitation, when no account has that email yet, creates the account and accepts the invitation.
- Otherwise the sign-in fails with `auth.oidc_account_exists` (an account has that email, so the person must sign in another way and link the provider) or `auth.oidc_not_invited`.

Matching by email would let anyone who controls a provider take over accounts, because providers are configured per workspace.

#### Workspace providers

Owners and admins with a session manage the workspace's own providers. Agents and apps can't, and others get `403` with `permission.denied`.

- `GET /v1/oidc-providers` lists every provider people can use on the workspace, sorted by name. Each has `source`: `deployment` for one from `MB_OIDC_PROVIDERS`, which can't be changed here, or `workspace`. The answer also has `redirect_uri`, the callback address to register at the provider: `https://<workspace host>/v1/auth/oidc/callback`.
- `POST /v1/oidc-providers` adds one with `name` (1 to 100 characters), `issuer`, `client_id` (1 to 500 characters) and optionally `client_secret` (up to 4096 characters; leave it out or send `null` for a public client). It answers `201` with the provider.
- `PUT /v1/oidc-providers/{providerId}` replaces a workspace provider's `name`, `issuer` and `client_id`. `client_secret` is replaced by a string and removed by `null`. When it is left out, the stored secret is kept, but only while the issuer stays the same, so a secret is never sent to another issuer. Otherwise none is kept.
- `DELETE /v1/oidc-providers/{providerId}` removes it and answers `204`. Every account's link to it goes too: people who signed in only with it sign in another way afterwards, and their existing sessions are not ended.

The `issuer` is an `https` URL with no user, query or fragment, at most 2048 characters. The server's requests to the provider (discovery, keys and the token exchange) only go to public addresses, never to loopback, private or link-local ones. `MB_OIDC_ALLOW_HTTP` (`specs/operations.md`) lifts both limits, for a provider on a network the operator trusts. Before saving, the server reads the issuer's discovery document, which must name the same issuer, and answers `422` with `oidc_provider.unreachable` when it can't. A workspace has at most 20 providers of its own (`422`, `oidc_provider.limit_reached`). An issuer that the workspace can already use, its own or deployment-wide, gets `409` with `oidc_provider.issuer_taken`. A provider from `MB_OIDC_PROVIDERS`, or of another workspace, gets `404` with `oidc_provider.not_found` on `PUT` and `DELETE`.

The client secret is encrypted with `MB_SECRET_KEY` and bound to the workspace and the provider, so it can't be read for any other. It is never returned; providers show `has_client_secret` instead. Saving a secret without `MB_SECRET_KEY` gets `422` with `oidc_provider.secret_key_missing`. A stored secret that can't be decrypted, because the key changed, makes sign-ins with the provider fail with `auth.oidc_failed` until an admin enters the secret again, and keeping it on `PUT` gets `422` with `oidc_provider.client_secret_unreadable`.

A workspace provider is stored in the control plane, not in the workspace's database, because the sign-in page lists providers and the callback finds them before a session exists. Its changes are recorded in the control plane's `oidc_provider_audit` table in the transaction that makes them, with the actor and the time, never the secret. Nothing about them is written to a workspace's event log, like the account changes below.

### Sessions

- The session token is an opaque string starting with `mbs_`. The server stores only its SHA-256 hash.
- The cookie is `mb_session`, with `HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/` and no `Domain`, so it is sent only to the workspace host that set it.
- A session expires after 30 days without use, and after 90 days in any case. Every sign-in creates a new session and replaces any `mb_session` cookie the request carried.
- `POST /v1/auth/sign-out` ends the current session and clears the cookie. `GET /v1/me/sessions` lists the person's sessions on this workspace, and `DELETE /v1/me/sessions/{sessionId}` ends one. `DELETE /v1/me/sessions` signs the person out everywhere on the workspace: it ends all their sessions there, including the current one (the cookie is cleared), and revokes every grant they approved there, with its tokens, so a lost device or a leaked connection loses access in one step.
- Disabling a human's actor, or removing them from the workspace, ends all their sessions there.
- Every request with a session checks the account's membership and actor again, so a removed or disabled person loses access at once.
- **Cross-site requests.** A request authenticated by the session cookie with a method other than `GET`, `HEAD` or `OPTIONS` must carry an `Origin` header whose host equals the host the request was sent to, which is the workspace's host. Otherwise it gets `403` with `problem.forbidden`. Requests with a bearer token are not affected.

People outside the workspace sign in as contacts instead, with their own codes and sessions (`specs/support-pages.md`).

Sign-ins, sign-outs and passkey or OIDC changes are recorded in the control plane's `account_audit` table, because accounts span workspaces. Nothing about them is written to a workspace's event log.
