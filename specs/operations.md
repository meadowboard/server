# Operations (draft)

Status: draft for maintainer review. Endpoints and settings for running the server. They are outside the versioned `/v1` API and carry no workspace data.

## Health endpoints

| Path | Purpose | Response |
|---|---|---|
| `GET /healthz` | Liveness: the process is up and serving HTTP. | Always `200` with `{"status":"ok"}`. |
| `GET /readyz` | Readiness: the server can reach the control-plane database. | `200` with `{"status":"ready"}`, or `503` with `{"status":"unavailable"}`. |

Neither endpoint needs authentication, and neither reveals versions, hostnames or error details.

## Configuration

The server reads its settings from environment variables.

| Variable | Default | Meaning |
|---|---|---|
| `MB_LISTEN_ADDR` | `:8080` | Address the HTTP server listens on. |
| `MB_CONTROL_PLANE_URL` | (required) | PostgreSQL connection string of the control-plane database. |
| `MB_MIGRATE_ON_START` | `true` | Migrate the control-plane and every workspace database before serving. |
| `MB_BASE_DOMAIN` | (none) | Requests to `<slug>.<MB_BASE_DOMAIN>` go to the workspace with that slug. |
| `MB_RATE_LIMIT_REQUESTS` | `1200` | Requests per minute per actor (`specs/api-conventions.md`). `0` disables the limit. |
| `MB_RATE_LIMIT_MUTATIONS` | `300` | Mutations per minute per actor. `0` disables the limit. |
| `MB_SYNC_REPLAY_DAYS` | `30` | How many days of events the sync feed replays before a client must load a new snapshot (`specs/events.md`). At least 1. |
| `MB_TRUSTED_PROXIES` | (none) | Comma-separated IP addresses and CIDR ranges of reverse proxies in front of the server, for example `10.0.0.0/8,fd00::/8`. See [Client addresses](#client-addresses). |
| `MB_DEFAULT_WORKSPACE` | (none) | Slug of the workspace for requests whose host is not under `MB_BASE_DOMAIN`, for example a self-hosted install with one workspace. |

A workspace's `db_dsn_ref` names where its connection string comes from. The only form so far is `env:<VARIABLE>`, which reads the connection string from that environment variable.

## Workspace routing

Every `/v1` request is addressed to one workspace, chosen from the request's host as described above. An unknown workspace gets `404` with `reason_key` `problem.workspace_unknown`. A suspended or deleting workspace, or one whose database can't be reached, gets `503` with `problem.workspace_unavailable`. Errors are RFC 9457 problem documents (`application/problem+json`) whose `title` is localised from the request's `Accept-Language`.

## Client addresses

The server uses a client's IP address where it has no actor to go by, for example to rate-limit requests without credentials (`specs/api-conventions.md`).

- When the connecting peer is not in `MB_TRUSTED_PROXIES`, the peer's address is the client's address, and `X-Forwarded-For` is ignored. With the default (no trusted proxies) the header is never believed, so a client can't pick its own address.
- When the peer is a trusted proxy, the server reads the `X-Forwarded-For` entries (all header lines, in order) from right to left and skips addresses that are trusted proxies too. The first address that isn't is the client's. If every entry is trusted, the leftmost one is used. An entry that isn't an IP address ends the walk, and the last address read is used.
- IPv4-mapped IPv6 addresses are treated as the IPv4 address. `Forwarded` (RFC 7239) and `X-Real-IP` are not read.
