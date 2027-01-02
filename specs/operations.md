# Operations (draft)

Status: draft for maintainer review. Endpoints and settings for running the server. They are outside the versioned `/v1` API and carry no workspace data.

## Health endpoints

| Path | Purpose | Response |
|---|---|---|
| `GET /healthz` | Liveness: the process is up and serving HTTP. | Always `200` with `{"status":"ok"}`. |
| `GET /readyz` | Readiness: the server can reach the control-plane database. | `200` with `{"status":"ready"}`, or `503` with `{"status":"unavailable"}`. |

Neither endpoint needs authentication, and neither reveals versions, hostnames or error details.

## Metrics

When `MB_METRICS_ADDR` is set, the server serves `GET /metrics` on that address only, never on the public listener, in the Prometheus text exposition format (version 0.0.4). It needs no authentication, so bind it to a private interface. Metrics never carry workspace slugs or ids, actor ids, item ids or anything else from a workspace as label values, so one deployment's metrics reveal nothing about its tenants and label cardinality stays bounded.

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `meadowboard_build_info` | gauge (always 1) | `version`, `go_version` | The running build. |
| `meadowboard_http_requests_total` | counter | `method`, `route`, `code` | Finished HTTP requests. `route` is the matched route pattern, such as `/v1/items/{itemId}`, or `other` when no route matched. `method` is `other` for a method the API doesn't serve. `code` is the status code. |
| `meadowboard_http_request_duration_seconds` | histogram | `method`, `route` | Time from reading the request to writing the last byte. Buckets: 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10. Sync stream connections are not counted here. |
| `meadowboard_mutations_total` | counter | `name`, `status` | Mutations by name and result status (`applied`, `proposed`, `conflict`, `rejected`), from the API and the sync socket. An unknown mutation name is counted as `other`. |
| `meadowboard_sync_connections` | gauge | | Open sync stream connections. Served once the sync stream is. |
| `meadowboard_outbox_pending` | gauge | `target_kind` (`webhook`, `automation`) | Outbox rows not delivered yet, across all workspaces. Served once webhook delivery is. |
| `meadowboard_webhook_deliveries_total` | counter | `result` (`delivered`, `failed`, `dropped`) | Webhook delivery attempts. `dropped` is a delivery given up after its last retry. Served once webhook delivery is. |
| `meadowboard_automation_runs_total` | counter | `result` (`ran`, `skipped`, `failed`, `retried`, `dropped`) | Automation runs (`specs/automations.md`). `dropped` is a run whose automation was deleted, disabled or changed first; `retried` is an attempt that hit an internal error and will be tried again. |
| `meadowboard_automation_run_seconds` | histogram | | Time from claiming an automation run to finishing it. Buckets: 0.01, 0.05, 0.1, 0.5, 1, 5, 30. |
| `meadowboard_rate_limited_total` | counter | `limit` (`requests`, `mutations`, `assistant`) | Requests answered with `429`. |
| `meadowboard_assistant_requests_total` | counter | `outcome` (`ok`, `provider_failed`, `timeout`, `cancelled`, `error`) | Setup assistant requests that reached the model. |
| `meadowboard_assistant_tool_calls` | histogram | | Tool calls per setup assistant request that reached the model. Buckets: 0, 1, 2, 5, 10, 20. |
| `meadowboard_assistant_provider_seconds` | histogram | | Duration of each chat model call the setup assistant makes. Buckets: 0.5, 1, 2.5, 5, 10, 20, 30, 60. |

Go runtime and process metrics (`go_*`, `process_*`) are served as well. New metrics may be added; a metric is renamed or removed only with the rules for breaking changes in `specs/api-conventions.md`.

## Logs

The server writes one JSON object per line to standard error, with at least `time` (RFC 3339), `level` and `msg`. Requests are logged at `info` with `method`, `route`, `status`, `duration_ms` and `request_id`; `request_id` is a UUIDv7 the server assigns to each request. It is returned in the `Meadowboard-Request-Id` header of every response and as `instance` (`urn:uuid:<request_id>`) in problem documents, so a user's error report can be matched to the log line. The server ignores a request id sent by the client. Logs never contain access tokens, client or webhook secrets, cookies, request or response bodies, or email addresses. They may contain actor ids and workspace slugs, because operators need them to investigate.

Automation runs log at `warn` when a run fails or is retried (with `automation`, `event_seq`, `attempt` and, for a failure, `reason_key` and `action`), at `info` when the server switches an automation off, and at `error` when a workspace's round fails. Skipped runs are not logged, and run logs never contain action args, comment text, item titles or filters.

## Web client

The server binary embeds a release of the web client (`meadowboard/web`), pinned in `WEB_CLIENT_VERSION` with the release archive's SHA-256, so each server release serves the client it was built and tested with. People open the workspace's URL and get the client; it talks to the same origin.

- Every path that isn't the API's (`/v1/`, `/oauth/`, `/.well-known/oauth-*`, `/mcp`, `/healthz`, `/readyz`) belongs to the client. A path naming one of its files serves that file. Any other path without a file extension serves `index.html`, so the client's own routes work when opened directly; a missing path with an extension, or any path under `/assets/`, gets `404`.
- Only `GET` and `HEAD` are served (`405` otherwise). Hidden files (a path segment starting with `.`) are never served.
- Files under `/assets/` have content hashes in their names and are sent with `Cache-Control: public, max-age=31536000, immutable`. Everything else, including `index.html` and the service worker, is sent with `Cache-Control: no-cache`, so a new release is picked up on the next load.
- Every response of the client carries `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin` and `Content-Security-Policy: frame-ancestors 'none'`, except paths under `/embed/` (embeddable views of public projects, such as `/embed/<key>/roadmap`), which carry `Content-Security-Policy: frame-ancestors *` so any site can frame them. Public project pages (`/p/<key>`) and embeds are client routes like any other.
- The client is served on every workspace host and without a workspace, whatever `MB_BASE_DOMAIN` and `MB_DEFAULT_WORKSPACE` say: the client reads its workspace from the API.
- A binary built without the client (a plain `go build` without fetching it first) serves only the API and logs that once at start.

## Configuration

The server reads its settings from environment variables.

| Variable | Default | Meaning |
|---|---|---|
| `MB_LISTEN_ADDR` | `:8080` | Address the HTTP server listens on. |
| `MB_CONTROL_PLANE_URL` | (required) | PostgreSQL connection string of the control-plane database. |
| `MB_MIGRATE_ON_START` | `true` | Migrate the control-plane and every workspace database before serving. See [Migrations](#migrations). |
| `MB_BASE_DOMAIN` | (none) | Requests to `<slug>.<MB_BASE_DOMAIN>` go to the workspace with that slug. |
| `MB_SMTP_URL` | (none) | Mail server for sign-in codes, invitations and notification emails, as `smtp://user:password@host:port` (STARTTLS required) or `smtps://…`. Without it the server can't send email, and only passkeys and OIDC work. |
| `MB_MAIL_FROM` | (none) | Sender address of the emails, for example `Meadowboard <no-reply@example.com>`. Required with `MB_SMTP_URL`. |
| `MB_PUBLIC_URL` | (none) | The URL people open for the default workspace (`MB_DEFAULT_WORKSPACE`) when `MB_BASE_DOMAIN` is not used, for example `https://tracker.example.com/`. Links in emails, such as invitations and notification emails, use it. |
| `MB_OIDC_PROVIDERS` | (none) | OIDC providers people can sign in with on every workspace, as a JSON array of `{"name", "issuer", "client_id", "client_secret"}` (`client_secret` may be empty for a public client). Each provider must allow the redirect URI `https://<workspace host>/v1/auth/oidc/callback`. A provider is identified by its issuer: keep the issuer stable, because accounts are linked to it. Removing a provider from the list stops sign-in with it. |
| `MB_VAPID_PRIVATE_KEY` | (none) | The deployment's VAPID key for Web Push (RFC 8292): a P-256 private key as 32 bytes, base64url without padding. Generate one with `meadowboard vapid-key`. Without it the server sends no push notifications, and the push endpoints answer `404` with `push.not_configured`. Keep it secret, and keep it stable: changing it invalidates every registered device. With it, the server checks every workspace's outbox for pushes every 5 seconds. Push services are contacted directly, never through `HTTPS_PROXY`. |
| `MB_VAPID_SUBJECT` | (none) | Contact for push services about this deployment, a `mailto:` or `https:` URL. Required with `MB_VAPID_PRIVATE_KEY`. |
| `MB_SECRET_KEY` | (none) | The key that encrypts secrets the server stores, such as model provider API keys, app signing secrets and OIDC client secrets: 32 bytes, base64url without padding. Generate one with `meadowboard secret-key`. Without it no such secrets can be stored. Keep it secret and stable: with a different key the stored secrets can't be read and must be entered again. |
| `MB_MODEL_PROVIDER_ALLOW_HTTP` | `false` | Allow `http` base URLs for model providers, for local models on a trusted network (see `specs/model-providers.md`). |
| `MB_OIDC_ALLOW_HTTP` | `false` | Allow a workspace's own OIDC providers to use `http` issuers and private network addresses, for a provider on a trusted network (see `specs/auth.md`). Providers in `MB_OIDC_PROVIDERS` may always do both. |
| `MB_TRUSTED_APP_HOSTS` | (none) | Comma-separated host names (or IP addresses) of apps on a network the operator trusts, for example `triage,github` for app containers next to the server. The server fetches manifests and catalogues from these hosts, delivers webhooks to them and calls their UI and tool endpoints even when they resolve to loopback or private addresses. `https` is still required. A host is matched exactly against the URL's host, so list each one the apps use. |
| `MB_MODEL_PROVIDER_ALLOWED_HOSTS` | (none) | Comma-separated hosts that model providers may use. When set, other hosts are rejected. |
| `MB_ANONYMOUS_READS` | `true` | Allow reading `public` projects without signing in (`specs/permissions.md`). |
| `MB_ANONYMOUS_RATE_LIMIT` | `120` | Requests per minute that one client IP address may make without credentials, across all workspaces. `0` disables the limit. |
| `MB_TRUSTED_PROXIES` | (none) | Comma-separated CIDR ranges of reverse proxies whose `X-Forwarded-For` header is trusted for the client IP address. Without it the TCP peer address is used. |
| `MB_RATE_LIMIT_REQUESTS` | `1200` | Requests per minute per actor (`specs/api-conventions.md`). `0` disables the limit. |
| `MB_RATE_LIMIT_MUTATIONS` | `300` | Mutations per minute per actor. `0` disables the limit. |
| `MB_RATE_LIMIT_ASSISTANT` | `10` | Setup assistant requests per minute per person (`specs/assistant.md`). `0` disables the limit; one request per person in flight is still the rule. |
| `MB_SYNC_REPLAY_DAYS` | `30` | How many days of events the sync feed replays before a client must load a new snapshot (`specs/events.md`). At least 1. |
| `MB_TRUSTED_PROXIES` | (none) | Comma-separated IP addresses and CIDR ranges of reverse proxies in front of the server, for example `10.0.0.0/8,fd00::/8`. See [Client addresses](#client-addresses). |
| `MB_METRICS_ADDR` | (none) | Address of a separate listener that serves `GET /metrics`, for example `127.0.0.1:9090`. Unset means no metrics listener. See [Metrics](#metrics). |
| `MB_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. See [Logs](#logs). |
| `MB_DEFAULT_WORKSPACE` | (none) | Slug of the workspace for requests whose host is not under `MB_BASE_DOMAIN`, for example a self-hosted install with one workspace. |

A workspace's `db_dsn_ref` names where its connection string comes from. The only form so far is `env:<VARIABLE>`, which reads the connection string from that environment variable.

## Migrations

`meadowboard migrate` migrates the control-plane database and every workspace database that is not being deleted, then exits. It exits with status `1` if any of them failed, so a deployment can run it as a separate step and stop on failure, with `MB_MIGRATE_ON_START=false` on the servers. It reads the same environment variables as `serve`.

With `MB_MIGRATE_ON_START` set, the server migrates the control-plane database and then every workspace database that is not being deleted, before it serves requests. A control-plane migration that fails stops the server. A workspace migration that fails is logged with the workspace id, and the server starts anyway, so one broken workspace doesn't take the others down.

A workspace is served only when its database has exactly the migrations of the running release. Otherwise, for example after a failed migration or with `MB_MIGRATE_ON_START=false` and a schema that is behind, requests to it get `503` with `problem.workspace_unavailable`. The check runs again on the next request, so a workspace becomes available as soon as its database is migrated, without a restart. `/readyz` reports only the control plane and stays `200`.

## Creating a workspace

`meadowboard workspace create --slug <slug> --db env:<VARIABLE> --owner <email>` creates a workspace with its first owner, then exits. It reads the same environment variables as `serve`, and the workspace database's connection string from the variable named by `--db`, which the servers need too. It:

1. checks its arguments: the slug is 1 to 63 lowercase letters, digits and hyphens, not starting or ending with a hyphen (so it is a valid host name label under `MB_BASE_DOMAIN`), and `--owner` is a bare email address;
2. migrates the control-plane database and adds the workspace to it, as `active`, with `db_dsn_ref` set to the `--db` value and `name` set to `--name` (an operator label, the slug by default; people name the workspace in its settings, `specs/config.md`);
3. migrates every workspace database, including the new one;
4. creates the owner's account if there is none (with the `--locale` locale, `en` by default) and adds them to the workspace with the `owner` role: their human actor is created (`actor.created`) and added (`member.added`), and both events have the new owner as actor and `on_behalf_of`, since nobody else is in the workspace yet. The membership is applied to the control plane before the command exits.

The owner then signs in with an email code (which needs `MB_SMTP_URL`, or `meadowboard sign-in-code` below), or an OIDC provider, and invites everyone else (`specs/members.md`).

A slug that is taken makes the command exit with status `1`. With `--if-missing`, a workspace that exists with the same `--db` is used instead, so the command can run on every deployment: it then only adds the owner if their account is not in the workspace yet, and never changes anyone's role. A workspace that exists with another database, or that is suspended or being deleted, is an error. Invalid arguments exit with status `2`. Running the command again after it failed finishes the job.

## Sign-in codes without a mail server

`meadowboard sign-in-code --workspace <slug> --email <email>` creates an email sign-in code (`specs/auth.md`, Email codes) for a member of an active workspace and prints it, as two groups of four characters, on standard output instead of emailing it. It lets the first owner of a server without `MB_SMTP_URL` sign in, add a passkey and set up OIDC. It reads the same environment variables as `serve` and needs only the control-plane database. The person enters their email address on the workspace's sign-in page and then the printed code.

- The code works like an emailed one: once, on that workspace only, for 10 minutes and 5 wrong guesses, and it invalidates the member's earlier unused codes. Only its hash is stored.
- Only members can get one. An address without an account, or whose account is not a member, and a slug that is not an active workspace exit with status `1` and print no code. Invitations are not accepted this way. Invalid arguments exit with status `2`.
- The code is never logged. The command logs that a code was created, with the workspace and expiry time, and writes the address and expiry time to standard error.

Anyone who can run the command can read the databases already, so it grants nothing new.

## Retention

Once an hour, and when it starts, the server deletes from every workspace database that is not being deleted the data that is kept only for a limited time: mutation results older than 90 days (`specs/events.md`, Retention) notifications older than 90 days (`specs/notifications.md`), OAuth authorization requests a day after they expired, registered OAuth clients that hold no grant or token 30 days after they were last used, replaced refresh tokens after 30 days (`specs/auth.md`), held submissions once they expired (`specs/requests.md`), and contacts' sign-in codes and sessions a day after they expired (`specs/support-pages.md`). From the control-plane database it deletes passkey challenges a day after they expired. It deletes in small batches, so it never holds long locks. A workspace that fails is logged with its slug and the others are still swept. Events are never deleted.

## Workspace routing

Every `/v1` request is addressed to one workspace, chosen from the request's host as described above. An unknown workspace gets `404` with `reason_key` `problem.workspace_unknown`. A suspended or deleting workspace, or one whose database can't be reached, gets `503` with `problem.workspace_unavailable`. Errors are RFC 9457 problem documents (`application/problem+json`) whose `title` is localised from the request's `Accept-Language`.

## Request timeouts

The server reads a request within 30 seconds and writes its response within 60 seconds. `POST /v1/assistant/setup` may take up to 120 seconds (`specs/assistant.md`) and extends its own write deadline to 130 seconds. A reverse proxy in front of the server needs a read timeout above 130 seconds for that path, or the person sees a proxy error while the assistant is still working.

## Client addresses

The server uses a client's IP address where it has no actor to go by, for example to rate-limit requests without credentials (`specs/api-conventions.md`).

- When the connecting peer is not in `MB_TRUSTED_PROXIES`, the peer's address is the client's address, and `X-Forwarded-For` is ignored. With the default (no trusted proxies) the header is never believed, so a client can't pick its own address.
- When the peer is a trusted proxy, the server reads the `X-Forwarded-For` entries (all header lines, in order) from right to left and skips addresses that are trusted proxies too. The first address that isn't is the client's. If every entry is trusted, the leftmost one is used. An entry that isn't an IP address ends the walk, and the last address read is used.
- IPv4-mapped IPv6 addresses are treated as the IPv4 address. `Forwarded` (RFC 7239) and `X-Real-IP` are not read.
