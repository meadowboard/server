---
name: dev-environment
description: Use at the start of Meadowboard server work in a fresh or cloud container: start Docker, Postgres, Keycloak and Authentik so tests can run.
---

# Dev environment

Integration tests use testcontainers and need Docker. Cloud containers have Docker installed but the daemon is not running.

## Start Docker

```sh
docker info >/dev/null 2>&1 || (dockerd >/tmp/dockerd.log 2>&1 &)
for i in $(seq 1 30); do docker info >/dev/null 2>&1 && break; sleep 1; done
docker info --format '{{.ServerVersion}}'
```

If it still fails, read `/tmp/dockerd.log` and report the error. Do not switch tests to a mocked database.

## Run things

- Unit tests: `go test ./internal/domain/...` (no Docker needed).
- Integration tests: `go test ./internal/store/... ./internal/events/...` (testcontainers starts Postgres; set `MB_TEST_PG_IMAGE=postgres:16`, `postgres:17` or `postgres:18` to test an older supported version).
- Full local stack: `docker compose -f deploy/compose.yaml up -d` (Postgres latest and the server, with one workspace; copy `deploy/.env.example` to `deploy/.env` first, see `docs/self-hosting.md`).
- OIDC tests: `go test ./internal/api/ -run 'TestOIDC_(Keycloak|Authentik)'` with `MB_TEST_KEYCLOAK_IMAGE` or `MB_TEST_AUTHENTIK_IMAGE` set (see `.github/workflows/go.yml`); Testcontainers starts the provider.

## Keep it light

The container has 4 cores and 15 GB of RAM. Stop the compose stack (`docker compose -f deploy/compose.yaml down`) when you no longer need it, and don't run the Keycloak and Authentik suites in parallel with the full Go suite.
