# meadowboard/server

Go backend, MCP server and the specs that define every Meadowboard contract.

Meadowboard is an open-source, agent-native project tracker: agents and apps work through one public API and MCP, and people supervise in a fast, accessible, local-first web client.

> **Pre-alpha.** Nothing here is usable yet. Not for production.

Licensed under the Apache License 2.0.

## Development

Requires Go 1.27 or newer and [golangci-lint](https://golangci-lint.run/) v2.

```sh
scripts/fetch-web-client.sh  # fetch the pinned web client release (optional)
go build ./cmd/meadowboard   # build the server binary
go test -short ./...         # unit tests
go test ./...                # unit and integration tests (needs Docker)
golangci-lint run            # lint, including the package boundary rules
```

`scripts/fetch-web-client.sh` downloads the web client release pinned in `WEB_CLIENT_VERSION`, checks its SHA-256 and unpacks it into `internal/webclient/dist`, so the binary embeds it and serves it beside the API. Without it the binary serves only the API.

Integration tests start PostgreSQL with [Testcontainers](https://golang.testcontainers.org/). They use the newest supported release by default; set `MB_TEST_PG_IMAGE=postgres:16` (or 17, 18) to test another one.

## Running

The server is one binary. `meadowboard serve` starts it and `meadowboard version` prints its version. It reads its settings from environment variables, listed with the health endpoints, metrics and logs in [`specs/operations.md`](specs/operations.md).

To build and run the container image:

```sh
docker build --build-arg VERSION=dev -t meadowboard .
docker run --rm -p 8080:8080 -e MB_CONTROL_PLANE_URL=postgres://… meadowboard
```

The image runs as a non-root user and contains only the binary, with the pinned web client embedded.

To run Meadowboard on your own server with PostgreSQL, see [docs/self-hosting.md](docs/self-hosting.md) and `deploy/compose.yaml`.

## Translations

[![Translation status](https://hosted.weblate.org/widget/meadowboard/server/svg-badge.svg)](https://hosted.weblate.org/projects/meadowboard/server/)

Translations are managed on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). English (`locales/en.json`) is the source language. Czech and German are translated in Weblate only, and Weblate sends the changes back as pull requests. To help translate, sign up on Weblate and pick a language. Please don't edit the translated catalogues here by hand.
