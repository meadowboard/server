<p align="center">
  <a href="https://meadowboard.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-dark.svg">
      <img src="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-light.svg" alt="Meadowboard" width="300">
    </picture>
  </a>
</p>

<p align="center">
  <strong>The Meadowboard server.</strong> One Go binary with the public API, the MCP server and the web client,<br>
  plus the specs that every other Meadowboard repository is built from.
</p>

<p align="center">
  <a href="#readme"><img src="https://img.shields.io/badge/status-pre--release-c2410c" alt="Status: pre-release"></a>
  <a href="https://github.com/meadowboard/server/actions/workflows/go.yml"><img src="https://img.shields.io/github/actions/workflow/status/meadowboard/server/go.yml?branch=main&label=CI" alt="CI"></a>
  <a href="https://github.com/meadowboard/server/tags"><img src="https://img.shields.io/github/v/tag/meadowboard/server?filter=specs-v*&label=specs" alt="Latest specs release"></a>
  <a href="https://github.com/meadowboard/server/pkgs/container/server"><img src="https://img.shields.io/badge/image-ghcr.io%2Fmeadowboard%2Fserver-2496ed" alt="Container image"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
  <a href="https://hosted.weblate.org/engage/meadowboard/"><img src="https://hosted.weblate.org/widget/meadowboard/server/svg-badge.svg" alt="Translation status"></a>
</p>

<p align="center">
  <a href="https://meadowboard.com">Website</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="#translations">Translate</a> ·
  <a href="SECURITY.md">Security</a>
</p>

> [!WARNING]
> **Meadowboard isn't stable yet.** There is no supported release, and the API, the data model and everything built on them can still change in breaking ways from one commit to the next. Please don't trust it with work you can't afford to lose. Trying it out and telling us what breaks is very welcome.

## What's in here

Meadowboard is an open-source project tracker built for teams where coding agents do much of the work. Agents and apps go through one public API and an MCP server, and people supervise in a fast, accessible, local-first web client. This repository is the part everything else talks to.

| Path | What it is |
|---|---|
| [`specs/`](specs) | The source of truth for every contract: the OpenAPI document, events, mutations, the app manifest and the sync protocol. Released on its own `specs-vX.Y.Z` tags; the SDKs are generated from it. |
| [`cmd/meadowboard`](cmd/meadowboard) | The server binary: the API at `/v1`, the MCP server at `/mcp`, and the web client. |
| [`internal/`](internal) | Domain logic, the PostgreSQL store, auth, events and webhooks, tenancy. |
| [`deploy/`](deploy) | Docker Compose files for running your own instance. |
| [`docs/`](docs) | Self-hosting, moving work in from other tools, connecting AI assistants, erasing data, releases, specs releases and architecture decision records. |

## Quick start

Run your own instance with Docker Compose and the published image:

```sh
git clone https://github.com/meadowboard/server.git && cd server
cp deploy/.env.example deploy/.env                          # then fill it in
docker run --rm ghcr.io/meadowboard/server:main secret-key  # the value for MB_SECRET_KEY
docker compose -f deploy/compose.yaml up -d
```

You'll need a host name with TLS in front of the server and a way for people to sign in (a mail server, an OIDC provider, or both). [docs/self-hosting.md](docs/self-hosting.md) walks through all of it, including updates and backups. Every setting the server reads is listed in [specs/operations.md](specs/operations.md).

## Development

You need Go 1.27 or newer, [golangci-lint](https://golangci-lint.run/) v2, and Docker for the integration tests.

```sh
go build ./cmd/meadowboard   # build the server binary
go test -short ./...         # unit tests
go test ./...                # unit and integration tests (starts PostgreSQL in Docker)
golangci-lint run            # lint, including the package boundary rules
```

- **Web client.** `scripts/fetch-web-client.sh` downloads the web client release pinned in `WEB_CLIENT_VERSION`, checks its SHA-256 and unpacks it into `internal/webclient/dist`, so the binary serves it beside the API. Without it the binary serves only the API.
- **PostgreSQL versions.** Integration tests use the newest supported release through [Testcontainers](https://golang.testcontainers.org/). Set `MB_TEST_PG_IMAGE=postgres:16` (or 17, 18) to test another one.
- **Container image.** `docker build --build-arg VERSION=dev -t meadowboard .` builds the same image CI publishes: the binary alone, with the pinned web client embedded, running as a non-root user.

## Contributing

You don't need anyone's permission to start. Some good ways in:

- **Report something.** A bug, a confusing error, a step missing from this README: [open an issue](https://github.com/meadowboard/server/issues/new). Security problems go through [SECURITY.md](SECURITY.md) instead, never a public issue.
- **Fix something.** Small pull requests get reviewed fastest. For anything bigger, open an issue first so we can agree on the approach. Changes to a contract (API, events, mutations, app manifest, sync) start in [`specs/`](specs).
- **Translate.** See below.

Before your first pull request, read [CONTRIBUTING.md](CONTRIBUTING.md). Two things matter from the start: every commit is signed off under the [DCO](https://developercertificate.org/) (`git commit -s`) and [signed](CONTRIBUTING.md#signed-commits) with a GPG or SSH key so GitHub shows it as Verified, and [AGENTS.md](AGENTS.md) holds the architecture rules, which apply to people and coding agents alike. Everyone taking part follows the [code of conduct](https://github.com/meadowboard/.github/blob/main/CODE_OF_CONDUCT.md).

## Translations

[![Translation status](https://hosted.weblate.org/widget/meadowboard/server/svg-badge.svg)](https://hosted.weblate.org/projects/meadowboard/server/)

Meadowboard is translated on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). English (`locales/en.json`) is the source language. Czech and German are translated in Weblate only, and Weblate sends the changes back as pull requests. To help, sign up on Weblate and pick a language. Please don't edit the translated catalogues here by hand: Weblate would overwrite the change.

## License

[Apache License 2.0](LICENSE). Every feature is open source; nothing is held back for a paid edition.

---

<sub>Meadowboard lives in several repositories: <b>server</b> · <a href="https://github.com/meadowboard/web">web</a> · <a href="https://github.com/meadowboard/sdk-go">sdk-go</a> · <a href="https://github.com/meadowboard/sdk-js">sdk-js</a> · <a href="https://github.com/meadowboard/app-github">app-github</a> · <a href="https://github.com/meadowboard/app-forgejo">app-forgejo</a> · <a href="https://github.com/meadowboard/app-triage">app-triage</a></sub>
