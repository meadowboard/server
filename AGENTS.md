# AGENTS.md — Meadowboard server

Rules for every coding agent working in this repository. They are binding. If a task conflicts with them, stop and ask the maintainer instead of working around them.

Meadowboard is a headless, agent-native project tracker. Humans supervise in a local-first web client. Agents and apps work through one public API and MCP. Sections 2–9 are shared across all Meadowboard repos and must stay identical in each. Change them everywhere at once.

## Repositories

| Repo | Contents |
|---|---|
| `meadowboard/server` | Go backend (single binary), MCP server, and **`specs/`**: the source of truth for every contract (OpenAPI, events, mutations, app manifest, sync protocol and conformance suite). `specs/` is released on its own `specs-vX.Y.Z` tags, which publish the specs and generated Go and TypeScript types. |
| `meadowboard/sdk-go` | Go SDK (`github.com/meadowboard/sdk-go`): client generated from the pinned specs, plus mutation helpers, event-stream consumer, webhook verification and OAuth. Regenerated automatically on every specs release. |
| `meadowboard/sdk-js` | TypeScript SDK (`@meadowboard/sdk`): the same scope as sdk-go. Regenerated automatically on every specs release. |
| `meadowboard/web` | Vue 3 + TypeScript client (Vite+), plus the `sync-core`, `ui` and `app-bridge` packages (published to npm) |
| `meadowboard/mobile` | Planned: Kotlin Multiplatform logic, SwiftUI and Jetpack Compose UIs |
| `meadowboard/app-*` | First-party apps. Public API and published SDKs only. |

No repository imports code from another except through published releases.

## 1. This repository

```
specs/              SOURCE OF TRUTH: openapi/, events/, mutations/, manifest/, sync/ (+ conformance/), tokens/
                    Released separately on specs-vX.Y.Z tags; no runtime code here
cmd/meadowboard/    Entry point (single binary; also serves the built web client)
internal/domain/    Pure domain logic. No SQL, no HTTP.
internal/store/     Store interface + Postgres implementation
internal/api/       HTTP handlers validated against specs/openapi
internal/mcp/       Remote MCP server at /mcp (Streamable HTTP, OAuth 2.1 via the server's own authorization server). Calls the system ONLY through internal/apiclient; a depguard lint rule forbids every other internal/ import
internal/apiclient/ Public API client generated from local specs/ with the same generator as meadowboard/sdk-go (so MCP gets new features in the same PR)
internal/events/    Audit log, outbox, webhooks, pull feed, client sync stream
internal/auth/      Email codes, passkeys, OIDC, OAuth 2.1 for agents/apps
internal/tenancy/   Control-plane DB, per-workspace DB routing, migrator
locales/            Server-side ICU message catalogues (emails, notifications, exports)
deploy/             docker compose file, Helm chart later
docs/adr/           Architecture decision records
```

`.claude/skills/` holds step-by-step procedures for agents: `test-first`, `systematic-debugging`, `verify-before-done` (shared with every repo), plus `add-mutation`, `add-migration` and `dev-environment`. Agents that don't load skills automatically should read the matching `SKILL.md` before starting that kind of task.

## 2. Non-negotiable architecture rules

1. **Specs before code.** Any change to an API endpoint, event, mutation, manifest field or sync behaviour starts as a change to `specs/` in `meadowboard/server`. The server implements it in the same PR. Other repos pin a `specs-v*` release (or the `next` pre-release channel until the first stable release) and bump it through Renovate PRs. Code is generated from or validated against the spec. A PR that changes behaviour without a spec change is rejected.
2. **No private API.** The web client, the MCP server and first-party apps use only the public API (`/v1`), the event stream and the sync protocol. Never add an internal-only endpoint or a shortcut into `internal/`.
3. **Domain stays pure.** `internal/domain` has no SQL, HTTP, time.Now() or randomness. Inject them.
4. **All database access goes through `internal/store`.** No SQL outside it. Use portable SQL. Postgres-specific features (pgvector, RLS, LISTEN/NOTIFY, JSONB) are allowed only inside `store/` behind named methods.
5. **Every write is an audited event.** Every state change is written in the same transaction as its audit event and outbox row. No write path skips this.
6. **Every write records provenance.** Every change records its actor (human, agent or app) and `on_behalf_of`. Never write a change without an actor.
7. **The server decides.** Client mutations are intents. The server re-runs them with full permission checks. Never trust client-computed results.
8. **Permissions decide what syncs.** Never send an item to a client, app or webhook that the recipient may not see. Confidential and embargoed items need an explicit test proving they don't leak.
9. **Tenancy.** Workspace data lives only in that workspace's database. The control-plane database holds accounts, routing and billing only. No query may span workspaces.
10. **IDs** are UUIDv7, generated in Go (server) or `sync-core` (client).
11. **Postgres support:** minimum 16, Compose ships the latest. CI tests every supported major version (currently 16, 17, 18 and 19) on every PR.
12. **Dependencies:** every new dependency needs a one-line justification in the PR. The license must be Apache-2.0-compatible (MIT, BSD, Apache, ISC, MPL-2.0 file-level). Never GPL, AGPL, SSPL, BSL or other source-available licenses. No UI component or ARIA libraries in `meadowboard/web`.

## 3. Accessibility contract (WCAG 2.2 AA, hard requirement)

- Every interactive component in `meadowboard/web` `packages/ui` follows the matching W3C WAI-ARIA Authoring Practices pattern and has an `a11y.md` contract: roles and states, keyboard map, focus behaviour and announcements.
- Every component and screen has axe-core checks and Playwright keyboard-only tests. A PR that adds UI without them is incomplete.
- Every drag interaction has a keyboard and single-pointer alternative (WCAG 2.5.7).
- Contrast is ≥ 4.5:1 for text (≥ 7:1 in the high-contrast theme), and targets are ≥ 24px (44px preferred).
- Never use `div`/`span` click handlers where a native element exists. Prefer native HTML before ARIA.
- Automated checks are not proof of accessibility. Flag anything that needs manual screen-reader verification in the PR description under "Manual a11y check needed".

## 4. Localisation contract

- No user-visible string is hard-coded, on the server or the client. Use ICU MessageFormat keys from `locales/`.
- Format numbers, dates, currencies, lists and plurals with `Intl` on the client and CLDR-based formatters in Go. Never concatenate translated fragments.
- Use CSS logical properties only (`margin-inline-start`, not `margin-left`).
- The pseudo-locale CI job must pass, which catches hard-coded and truncated strings.
- New keys go into `en` only. Translators add `cs` and `de` in Weblate. Never machine-translate into the catalogues.

## 5. Testing

- Go: table-driven unit tests for `domain/`, and integration tests against real Postgres via testcontainers. No database mocks in store tests.
- Contract tests: every endpoint and event is validated against the pinned specs release in CI.
- Sync: `meadowboard/web` `packages/sync-core` (and later the Kotlin client) must pass the conformance suite from the pinned specs release (`specs/sync/conformance/`).
- Auth: OIDC flows run against Keycloak and Authentik in CI.
- After a failure, re-run only what failed while fixing. Run the full suite before marking a PR ready.
- Never skip, disable or loosen a test to get green. If a test is wrong, fix it in a separate commit and explain why.

## 6. Security

- Treat all input as hostile, including content from agents, apps and forge issues. Validate it against the specs.
- App iframes are sandboxed (`sandbox` without `allow-same-origin` unless the manifest grants it), and the postMessage bridge checks origin and scopes.
- Webhooks are signed (HMAC-SHA256, timestamped) and retried with backoff.
- No secrets in the repository, logs or test fixtures.
- Report security issues privately following `SECURITY.md`. Never put them in public issues or PR text.

## 7. Workflow

- One logical change per PR, small enough to review in 15 minutes. Split larger work.
- Every PR has exactly one commit. Put follow-up changes into that commit (`git commit --amend`) and update your own PR branch with `git push --force-with-lease`.
- Branches are named `agent/<short-topic>`.
- Commits use Conventional Commits (`feat:`, `fix:`, `docs:`, `spec:`, `refactor:`, `test:`, `chore:`).
- **DCO:** every commit is signed off (`git commit -s`). An agent works under the direction of a maintainer who has agreed to certify its work: its commits are authored as that maintainer (using their GitHub noreply address), carry that maintainer's `Signed-off-by:`, and credit the agent with a `Co-Authored-By:` trailer. Agents never sign off as anyone who has not agreed to this. A maintainer reviews every agent PR and squash-merges it on GitHub, so the human who certified the change is responsible for it.
- **Signed commits:** agent commits are SSH-signed so GitHub shows them as Verified. When the environment provides `MB_SIGNING_KEY` (a base64-encoded SSH private key whose public half is registered as a GitHub signing key for the commit author), run this once per session before the first commit, never print the key, and keep following the DCO rule above:

  ```sh
  command -v ssh-keygen >/dev/null || sudo apt-get install -y openssh-client
  umask 077 && mkdir -p ~/.ssh
  printf '%s' "$MB_SIGNING_KEY" | base64 -d > ~/.ssh/meadowboard_signing
  chmod 600 ~/.ssh/meadowboard_signing
  git config --global gpg.format ssh
  git config --global gpg.ssh.program ssh-keygen
  git config --global user.signingkey ~/.ssh/meadowboard_signing
  git config --global commit.gpgsign true
  ```

  The commit author (`git config user.email`) must be the account that owns the key, as the DCO rule above describes; otherwise GitHub reports `unknown_key`. After pushing, `gh api repos/<owner>/<repo>/commits/<sha> --jq .commit.verification` should report `"verified": true`.
- Every PR description covers what changed, why, which spec changed, how it was tested, "Manual a11y check needed" if any, and any new dependencies with their licenses.
- Record significant decisions as an ADR in `docs/adr/`.
- **Public text stays clean.** Everything in these repositories is public: PR titles and descriptions, commit messages, branch names, code comments, docs, issues and review replies. Describe each change on its own terms, as an outside contributor would read it. Never mention internal planning or tooling: milestone or phase codes, roadmaps and planning notes, chats, threads, sessions, internal links, file paths outside the repo, customers, pricing or business plans, or who asked for the change.

## 8. Changes that always need the maintainer's review

Open these as draft PRs and ask for review. Never self-merge them:

- Any change under `specs/` in `meadowboard/server` (enforced with CODEOWNERS).
- Auth, permissions, tenancy, sync filtering, or anything touching confidential items.
- Database migrations.
- New dependencies.
- Anything in `.github/workflows/` or release tooling.
- License, `AGENTS.md`, `SECURITY.md` or `CONTRIBUTING.md`.

## 9. Do not

- Add a private or internal endpoint, or let any client bypass `/v1`.
- Write SQL outside `internal/store`.
- Add a UI or ARIA component library, or React.
- Hard-code user-visible strings or physical CSS directions.
- Add GPL, AGPL, SSPL, BSL or other source-available dependencies.
- Gate a feature behind a paid edition. All features are open source.
- Rewrite history on shared branches or force-push someone else's branch.
