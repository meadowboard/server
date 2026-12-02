# Specs releases

`specs/` is the contract every Meadowboard client is built from. It is released separately from the server, on its own tags, and the SDKs regenerate from each release automatically.

## Versions

| Tag | Published as |
|---|---|
| `specs-vX.Y.Z` | a GitHub release |
| `specs-vX.Y.Z-rc.N` | a GitHub pre-release |

Specs versions follow semantic versioning: a breaking change to any contract bumps the major version (the minor version before 1.0).

Each consumer pins a version: the SDK repositories (`meadowboard/sdk-go`, `meadowboard/sdk-js`) in their `SPECS_VERSION` file, other repositories such as `meadowboard/web` through Renovate.

## What happens on a release

1. `.github/workflows/specs-release.yml` checks the tag, lints the OpenAPI document and creates a GitHub release with `specs-vX.Y.Z.tar.gz` attached.
2. Each SDK repository runs a scheduled `regenerate` workflow that reads this repository's public tags. When it finds a newer `specs-v*` tag than its `SPECS_VERSION`, it regenerates the client and opens a pull request from a `specs/update` branch, then runs its CI on that commit.
3. A maintainer reviews and squash-merges that PR, then releases the SDK under its own semantic version.

No workflow holds a credential for another repository: this repository only publishes, and each SDK pulls with its own short-lived `GITHUB_TOKEN`.

## Cutting a release

```sh
git tag -s specs-v0.1.0 -m "specs v0.1.0"
git push origin specs-v0.1.0
```
