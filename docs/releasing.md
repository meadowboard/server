# Releasing the server

Server releases are cut from the tip of `main` with the manual `release` workflow (Actions → release → Run workflow), or from the command line:

```sh
gh workflow run release.yml -R meadowboard/server                     # the computed version
gh workflow run release.yml -R meadowboard/server -f dry_run=true     # only show it
```

The specs have their own releases on `specs-vX.Y.Z` tags; see [specs-releases.md](specs-releases.md). Release the specs first when the server should report a new specs version.

## Version

The version follows from the [Conventional Commits](https://www.conventionalcommits.org/) on `main` since the last `vX.Y.Z` tag (`scripts/release/next-version.sh`). Pull requests are squash-merged, so each commit is one pull request title:

| Commits since the last release | Bump |
|---|---|
| a breaking change (`feat!:`, `fix!:`, … or a `BREAKING CHANGE:` footer) | major, or minor before 1.0.0 |
| at least one `feat:` | minor |
| anything else (`fix:`, `docs:`, `chore:`, …) | patch |

With no earlier release, the first one is 0.1.0.

## What the workflow does

1. Works out the version and the notes, and refuses to go on when the tag exists, when it doesn't run on the tip of `main`, or when any workflow that ran for that commit on `main` hasn't passed. With `dry_run` it stops here; the version and the notes are in the run's summary.
2. Builds `meadowboard` for Linux and macOS on amd64 and arm64 with the web client pinned in `WEB_CLIENT_VERSION` embedded (`scripts/release/build.sh`), and creates a draft GitHub release with the archives and `SHA256SUMS`. Its notes are the ones GitHub generates: every pull request with its author and number, new contributors and a link to the full changelog.
3. Publishes the container image as `ghcr.io/meadowboard/server:<version>` (and `latest`) through `image.yml`.
4. Publishes the release, which creates the `vX.Y.Z` tag.

If a step fails, the draft release shows how far it got. Delete the draft and run the workflow again.
