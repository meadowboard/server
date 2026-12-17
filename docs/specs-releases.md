# Specs releases

`specs/` is the contract every Meadowboard client is built from. It is released separately from the server, on its own tags, and the SDKs regenerate from each release automatically.

## Versions

| Tag | Published as |
|---|---|
| `specs-vX.Y.Z` | a GitHub release |
| `specs-vX.Y.Z-rc.N` | a GitHub pre-release |

Specs versions follow semantic versioning. The version of a release follows from the [Conventional Commits](https://www.conventionalcommits.org/) on `main` since the last stable `specs-vX.Y.Z` tag, counting only the commits that changed `specs/` (`scripts/release/next-version.sh --prefix specs-v --path specs/`). Pull requests are squash-merged, so each commit is one pull request title:

| Commits since the last specs release | Bump |
|---|---|
| a breaking change (`spec!:`, `feat!:`, … or a `BREAKING CHANGE:` footer) | major, or minor before 1.0.0 |
| at least one `feat:` | minor |
| anything else (`spec:`, `fix:`, `docs:`, …) | patch |

A server binary or image reports the specs release its commit contains, the nearest `specs-v*` tag (`scripts/release/specs-version.sh`), as `specs_version`; a build without it reports `dev`. Release the specs before a server release that should report them.

Each consumer pins a version: the SDK repositories (`meadowboard/sdk-go`, `meadowboard/sdk-js`) in their `SPECS_VERSION` file, other repositories such as `meadowboard/web` through Renovate.

## What happens on a release

1. `.github/workflows/specs-release.yml` works out the version and refuses to go on when the tag exists, when it doesn't run on the tip of `main`, or when any workflow that ran for that commit on `main` hasn't passed. It lints the OpenAPI document, tags the commit and creates a GitHub release with `specs-vX.Y.Z.tar.gz` attached. The archive holds `specs/` and `locales/en.json`. The notes are the ones GitHub generates (every pull request with its author and number, new contributors and a link to the full changelog), kept to the pull requests that changed `specs/`.
2. Each SDK repository runs a scheduled `regenerate` workflow that reads this repository's public tags. When it finds a newer `specs-v*` tag than its `SPECS_VERSION`, it regenerates the client and opens a pull request from a `specs/update` branch, then runs its CI on that commit.
3. A maintainer reviews and squash-merges that PR, then releases the SDK under its own semantic version.

No workflow holds a credential for another repository: this repository only publishes, and each SDK pulls with its own short-lived `GITHUB_TOKEN`.

## Cutting a release

Run the manual `specs-release` workflow on `main` (Actions → specs-release → Run workflow), or from the command line:

```sh
gh workflow run specs-release.yml -R meadowboard/server                     # the computed version
gh workflow run specs-release.yml -R meadowboard/server -f dry_run=true     # only show it
```

