# Contributing to Meadowboard

Thanks for your interest. Meadowboard is pre-alpha, so expect things to move quickly.

## How changes are made

- Read `AGENTS.md` first. Its rules apply to people and coding agents alike.
- Contract changes (API, events, mutations, app manifest, sync) start in `specs/` in `meadowboard/server`.
- One logical change per pull request, small enough to review in 15 minutes.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/).

## Developer Certificate of Origin

Meadowboard uses the [Developer Certificate of Origin](https://developercertificate.org/) instead of a CLA. You keep your copyright and license your contribution under the Apache License 2.0.

Sign off every commit:

```sh
git commit -s
```

This adds `Signed-off-by: Your Name <you@example.com>` and certifies that you have the right to submit the change under the project's license.

Much of Meadowboard is written by coding agents under a maintainer's direction. Agents never sign off on a person's behalf. A maintainer reviews every agent pull request and squash-merges it on GitHub, which adds the maintainer's `Signed-off-by:`.

## Reporting security issues

Never in public issues or pull requests. See `SECURITY.md`.
