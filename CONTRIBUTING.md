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

Much of Meadowboard is written by coding agents under a maintainer's direction. That maintainer certifies the agent's work: agent commits are authored as the maintainer, carry the maintainer's `Signed-off-by:`, and credit the agent with a `Co-Authored-By:` trailer. Agents never sign off as anyone who has not agreed to this. A maintainer reviews every agent pull request and squash-merges it on GitHub.

## Signed commits

A pull request can only be merged when every commit in it is signed, so GitHub shows it as **Verified**. Signing is separate from the sign-off above: the sign-off is a line of text, the signature is cryptographic. You can sign with a GPG key or, often simpler, the SSH key you already push with:

```sh
git config --global gpg.format ssh
git config --global user.signingkey ~/.ssh/id_ed25519.pub
git config --global commit.gpgsign true
```

Then add the same public key to your GitHub account as a **Signing key** (Settings → SSH and GPG keys). GitHub's guide covers both options: [Signing commits](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-commits).

Commit with `git commit -s` as before: the commit is then both signed off and signed.

## Translations

Translations are managed on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). Add new messages to the English catalogue only. Czech and German are translated in Weblate only: never edit them by hand or machine-translate into them, because Weblate would overwrite the change.

## Reporting security issues

Never in public issues or pull requests. See `SECURITY.md`.
