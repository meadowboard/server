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

A workspace's `db_dsn_ref` names where its connection string comes from. The only form so far is `env:<VARIABLE>`, which reads the connection string from that environment variable.
