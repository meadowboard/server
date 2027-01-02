# Meadowboard specs

This directory is the source of truth for every contract between the server and its clients: the web client, the SDKs, the MCP server, agents and apps. A change to an endpoint, event, mutation, manifest field or sync behaviour starts here, and the server implements it in the same pull request (`AGENTS.md`, rule 1).

The specs are released on their own `specs-vX.Y.Z` tags. Other repositories pin a release and generate or validate their code against it.

## Releases

Each release attaches `specs-vX.Y.Z.tar.gz`, which holds this directory and `locales/en.json`, the English text of every message key, so clients can show a new `reason_key` without reading this repository. It holds no generated code: the SDKs generate their own types from it. How tags, pre-releases and SDK updates work is in [`docs/specs-releases.md`](../docs/specs-releases.md).

## Where to find what

| Document | Defines |
|---|---|
| [`openapi/v1.yaml`](openapi/v1.yaml) | Every machine-readable schema: the `/v1` operations, mutation args, event payloads, the app manifest and the sync stream messages (see `docs/adr/0002-mutation-args-in-openapi.md`). |
| [`api-conventions.md`](api-conventions.md) | Rules every operation shares: request bodies, paging, rate limits, caching, cross-origin requests and deprecation. |
| [`auth.md`](auth.md) | Actors, access tokens, scopes and the OAuth token endpoint. |
| [`filters.md`](filters.md) | The item filter language that views, queries and offline clients share, with conformance vectors in [`filters/conformance/`](filters/conformance/README.md). |
| [`preferences.md`](preferences.md) | Each person's theme, contrast, density, motion, sidebar side, language, first day of the week and clock, synced to every client. |
| [`insights.md`](insights.md) | Charts of how items moved over time: burn-up, cumulative flow and cycle time. |
| [`time-tracking.md`](time-tracking.md) | Time spent on items, whose time it is, timers and timesheets. |
| [`dispatch.md`](dispatch.md) | Handing agents their next item, and stopping while review is full. |
| [`views.md`](views.md) | Saved views: what they hold, which items they show, who sees and changes them, and the built-in views. |
| [`favorites.md`](favorites.md) | Each person's pinned projects, teams, views, cycles and releases. |
| [`config.md`](config.md) | The whole workspace configuration in one document, its schema and its version. |
| [`change-sets.md`](change-sets.md) | Configuration changes drafted together, reviewed and applied by an owner or admin. |
| [`fields.md`](fields.md) | Custom fields defined for the workspace or a project. |
| [`automations.md`](automations.md) | Rules that run item mutations when items change. |
| [`item-templates.md`](item-templates.md) | Starting points for new items of a project. |
| [`intakes.md`](intakes.md) | The ways people outside the workspace reach a project's team, such as support or security reports. |
| [`requests.md`](requests.md) | What people outside the workspace send through an intake, the contacts who send it, and the conversation with them. |
| [`support-pages.md`](support-pages.md) | The pages where contacts sign in, write to an intake and read their requests. |
| [`initiatives.md`](initiatives.md) | Workspace-wide goals that group projects of any team. |
| [`playbooks.md`](playbooks.md) | Setup playbooks that turn a few answers into a change set. |
| [`assistant.md`](assistant.md) | The built-in setup assistant that drafts a change set from a conversation. |
| [`teams.md`](teams.md) | Teams: grouping projects and people inside a workspace, and what team membership lets you see. |
| [`permissions.md`](permissions.md) | Who may see and change what: roles, project visibility, confidential and embargoed items. |
| [`data-model.md`](data-model.md) | Tables and the rules they follow: statuses, priority, rank, item references. |
| [`mutations/`](mutations/README.md) | One page per named mutation: args, permissions, validation, effects, concurrency and the optimistic client effect. The README holds the shared rules and the autonomy table. |
| [`events.md`](events.md) | The event envelope, the event catalogue and retention. |
| [`erasure.md`](erasure.md) | Erasing the text of deleted items and comments from the append-only event log. |
| [`mutations-and-sync.md`](mutations-and-sync.md) | What a sync client does: its queue, confirmation, rollback, purges and gaps. |
| [`sync/stream.md`](sync/stream.md) | The sync WebSocket wire protocol. |
| [`sync/conformance/`](sync/conformance/README.md) | Test vectors every sync client must pass. |
| [`webhooks.md`](webhooks.md) | Webhook delivery, signatures and secret rotation, with [`webhooks/test-vectors.json`](webhooks/test-vectors.json) for verifiers. |
| [`app-manifest.md`](app-manifest.md) | What an app declares: scopes, UI slots, custom fields and MCP tools, and how its tools are called. |
| [`mcp.md`](mcp.md) | The built-in MCP server: tool names, schemas, results and which tools a caller sees. |
| [`operations.md`](operations.md) | Running the server: health endpoints, configuration, metrics, logs and client addresses. |

## Conventions

- Most documents start with `Status: draft for maintainer review` until the first stable release.
- Message keys (`reason_key`, `name_key`) have English text in `locales/en.json`. Clients translate keys themselves; nothing else in an API response is translated.
- Examples use the project key `MDW` and shortened UUIDv7 ids such as `0193…`.
- Every change here needs the maintainer's review (`AGENTS.md`, section 8).
