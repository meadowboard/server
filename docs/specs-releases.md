# Specs releases

`specs/` is the contract every Meadowboard client is built from. It is released separately from the server, on its own tags, and the SDKs regenerate from each release automatically.

## Channels

| Channel | Trigger | SDKs pin |
|---|---|---|
| release | a `specs-vX.Y.Z` tag | the tag |
| pre-release | a `specs-vX.Y.Z-rc.N` tag (published as a GitHub pre-release) | the tag |
| next | a push to `main` that changes `specs/` | the commit |

Each SDK repository (`meadowboard/sdk-go`, `meadowboard/sdk-js`) pins one of these in its `SPECS_VERSION` file. Other repositories, such as `meadowboard/web`, pin a version the same way and bump it through Renovate.

## What happens on a release

1. `.github/workflows/specs-release.yml` checks the tag, lints the OpenAPI document and creates a GitHub release with `specs-vX.Y.Z.tar.gz` attached.
2. It sends a `specs-release` repository dispatch, with the version and channel, to each SDK repository.
3. Each SDK runs its `regenerate` workflow: it writes the version to `SPECS_VERSION`, regenerates the client and opens (or updates) a pull request from a `specs/<channel>` branch. The SDK's own CI then tests the generated code.
4. A maintainer reviews and squash-merges that PR, then releases the SDK under its own semantic version.

The `next` channel keeps a single rolling PR per SDK, so unreleased spec changes show up early without flooding the queue.

## Cutting a release

```sh
git tag -s specs-v0.1.0 -m "specs v0.1.0"
git push origin specs-v0.1.0
```

Specs versions follow semantic versioning: a breaking change to any contract bumps the major version (the minor version before 1.0).

## One-time setup

Workflows can't open PRs in other repositories with their default token, and PRs opened with it don't trigger CI. A small GitHub App does both:

1. Create a GitHub App owned by the `meadowboard` organization, with no webhook, and these repository permissions: Contents read and write, Pull requests read and write.
2. Install it on `server`, `sdk-go` and `sdk-js`.
3. Add an organization variable `SPECS_BOT_APP_ID` with the app ID, and an organization secret `SPECS_BOT_PRIVATE_KEY` with a private key generated for the app. Give `server`, `sdk-go` and `sdk-js` access to both.

Regeneration commits are authored and signed off by the app's bot account.
