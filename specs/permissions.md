# Permissions

Status: draft for maintainer review.

The server decides what every request may see and do. The same rules filter API reads, the sync stream, webhooks and the MCP server. An entity the caller may not see is reported exactly like one that does not exist.

## The caller

Every request resolves to a **viewer**:

| Field | Humans (session) | Agents (token) | Apps (token) |
|---|---|---|---|
| actor | the human | the agent | the app |
| principal | the human | the human the token acts for (the agent's owner) | the human the token acts for, or the app itself |
| role | the human's workspace role | the principal's workspace role | the principal's role; `member` when the app acts for itself |
| scopes | all scopes | the token's scopes | the token's scopes |

Workspace roles (`owner`, `admin`, `member`, `guest`) live in the control plane's `workspace_members`, because they belong to the account's membership of the workspace. The API resolves the role once per request and passes the viewer to `store/`. A human without a `workspace_members` row, or whose actor is disabled, can't use the workspace. If the principal is disabled or is no longer a member, a token acting for that principal is rejected too (`401`), and the token endpoint refuses to issue new ones (`invalid_client`), so an agent whose owner left stops at the token endpoint instead of retrying a `401` forever.

An app that acts for the caller of one of its MCP tools (`specs/app-manifest.md`, Acting for the caller) has the caller's principal as its principal. Wherever the rules below name the actor's own memberships or access, the caller counts instead of the app, so the app sees exactly what the caller sees.

A token never gives an agent or an app more than its principal could do. Scopes narrow it further.

## Anonymous readers

A `public` project is readable without signing in. A request that carries no credentials at all (no `Authorization` header and no session cookie) gets the **anonymous viewer**: no actor, no principal, the role `public`, and the scopes `projects:read`, `items:read` and `comments:read`. A request whose credentials are invalid, expired or revoked still gets `401` (`specs/auth.md`). It never falls back to the anonymous viewer.

The anonymous viewer:

- sees only `public`, non-archived projects, and only the items in them that are not restricted. Explicit access never applies to it, because it has no `confidential:read` scope and no identity.
- may call only the operations whose `security` in `specs/openapi/v1.yaml` includes the empty requirement `{}`: `listProjects`, `getProject`, `listItems`, `getItem`, `getItemByRef`, `listComments`, `getItemTimeline` and `searchItems`. Every other operation answers `401` with `problem.unauthorized`, so a caller can't tell an anonymous-readable endpoint that holds nothing from a missing one.
- never submits mutations, never opens the sync stream or the event feed, and never gets webhooks, proposals, members, agents or apps.
- sees actors only as `ActorRef` (id and kind). Emails and other account details are never part of an anonymous response.
- is rate limited per client IP address (`MB_ANONYMOUS_RATE_LIMIT` in `specs/operations.md`). Over the limit it gets `429` with `problem.rate_limited` and a `Retry-After` header.

Operators can turn anonymous reads off for a deployment with `MB_ANONYMOUS_READS=false`. Then a `public` project behaves like a `workspace` project and every request without credentials gets `401`.

Every rule in this section has a test with a confidential item, an embargoed item and a `workspace` project in the same workspace, proving that the anonymous viewer gets none of them from any operation.

## Projects

A viewer can see a project when one of these is true:

- The role is `owner` or `admin`.
- The project is `public` (this includes the anonymous viewer, see above).
- The project is `workspace` and the role is `member`.
- The principal or the actor is in `project_members` for the project.
- The principal or the actor is a member of the project's team (`team_members`, see [`teams.md`](teams.md)).

So guests see only `public` projects and projects they were added to, directly or through a team. A `private` project is visible only to its members, owners and admins. The creator of a `private` project is its first member.

## Items

A viewer can see an item when it can see the item's project and the item is not **restricted**, or the viewer has **explicit access** to it.

An item is restricted while `confidential` is true or `embargo_until` is in the future (by the server clock at the time of the request).

Explicit access to a restricted item needs both of these:

1. The `confidential:read` scope. Sessions have it implicitly. A token has it only when it was explicitly granted.
2. One of these:
   - The role is `owner` or `admin`.
   - The principal or the actor created the item.
   - The principal or the actor is the item's assignee.
   - The principal or the actor is in `item_access` for the item.

Comments, attachments, links, custom field values, proposals and events about an item are visible exactly when the item is. A link is visible only when both of its items are.

## Actors

`listActors` and the actor references in snapshots follow these rules:

- Owners, admins and members see every actor of the workspace. Contacts (`specs/requests.md`) are actors but not members: `listActors` leaves them out.
- Guests see themselves, the members of projects they can see, and the actors referenced by what they can see: creators and assignees of visible items, authors of visible comments and proposals, and the actors of visible events.
- An agent or app sees what its principal sees, and needs the `members:read` scope for `listActors`.

Seeing an actor reveals only its id, kind, display name and status. Never the email address or other account details, which live in the control plane.

## Reads

Every read operation names the scopes it needs in its `x-meadowboard-scopes` extension in `openapi/v1.yaml`. The token needs at least one of them; without any, the operation answers `403 permission.scope_missing`. Sessions have all scopes. Scope is checked before visibility, so a token without the scope gets `403` even for something it could not see, and a token with it gets `<kind>.not_found` for what it can't see.

| Scope | Reads |
|---|---|
| `projects:read` | projects with their statuses, labels, cycles, releases, updates, item templates, intakes (not for guests), documents and links, teams, initiatives (not for guests), and views |
| `items:read` | items, search, filter queries, timelines, proposals, worklogs, the caller's timer |
| `comments:read` | comments |
| `members:read` | agents and agent statistics |
| `requests:read` | requests from outside the workspace, with their contacts, messages and notes; see `specs/requests.md` for who sees which |

Proposals are readable with `items:read` alone, including a proposed comment's body, because the reviewer of a proposal needs the whole change. Comments already posted need `comments:read`.

`GET /v1/me` needs no scope.

The sync snapshot needs `projects:read` or `items:read`. Without `items:read` its `items`, `item_links`, `comments` and `attachments` lists are empty; without `comments:read`, `comments` is empty.

The pull feed, the sync stream and webhooks need no particular scope. They leave out the events whose subject the token's scopes don't cover:

| Subject | Needs |
|---|---|
| project, status, label, cycle, release, project_update, item_template, document, project_link | `projects:read` or `items:read` |
| team | `projects:read` or `items:read`; a guest gets only the events of teams it is in |
| intake | `projects:read` or `items:read`, the project visible, and not a guest |
| request | `requests:read`, and the request visible (`specs/requests.md`, Who sees what) |
| held_submission | `requests:read`, and the intake's requests visible |
| contact | `requests:read`, and an owner or admin |
| initiative | `projects:read` or `items:read`, and not a guest; `initiative.project_added` and `initiative.project_removed` also need the project to be visible |
| view | `projects:read` or `items:read`; see specs/views.md for who sees which view |
| item, attachment, worklog, proposal | `items:read` |
| comment | `items:read` and `comments:read` |
| actor | `members:read`, and a principal who is not a guest |
| change_set | `config:propose` or `projects:write`; only the author, owners and admins (specs/change-sets.md) |
| settings | `projects:read` or `items:read`, and a signed-in viewer |
| field | as project for a project's field; as settings for a workspace-wide field |
| automation | as field |

The visibility rules below apply on top of the scopes.

## Writes

Mutations first check scopes (`permission.scope_missing`), then visibility (`<kind>.not_found`), then the rules on their own page (`permission.denied`). Guests can't write except to comment on items they can see, where the mutation allows it. Making an item restricted, or granting access to it, is limited to owners, admins and the viewers who already have explicit access.

## Losing access

When a viewer loses access to something it could see, the sync stream sends that viewer `access.revoked` for the subject. This happens when a role changes, a member is removed, an item becomes restricted, or an embargo starts. The client then purges the subject. Webhooks for apps follow the same rule.

## Gaining access

When a viewer gains access to a project or item it could not see, the sync stream, the pull feed and app webhooks give that viewer `access.granted` for the subject, and the client loads it through the API (`specs/events.md`, Gaining access). This happens when an item stops being restricted (including when its embargo ends, which the server records as `item.embargo_ended`), access is granted, the viewer becomes the assignee, the viewer joins a private project or the project's visibility widens, or an item moves into a project the viewer can see.

## Enforcement

Visibility is applied in SQL inside `internal/store`, through named methods that take the viewer. No code outside `store/` filters results after the fact. Every rule above has a test proving that a viewer without access gets nothing, both from reads and from the event stream.
