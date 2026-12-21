# updateProject (version 1)

Rename a project or change its visibility, icon, dates, state, description, lead, team or features.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateProjectArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | The project. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–200 characters) |
| `fields.visibility` | `workspace` \| `private` \| `public` | no | `workspace`: every member. `private`: members added to the project. `public`: also readable without signing in. |
| `fields.icon` | string \| null | no | One emoji shown next to the project name, possibly a sequence such as a flag or a skin-tone variant, or null for the default icon. Plain text is rejected with `mutation.args_invalid`. |
| `fields.starts_on` | string \| null (date) | no | The planned start day, or null for none. |
| `fields.target_on` | string \| null (date) | no | The planned day to finish, or null for none. Not before `starts_on`. |
| `fields.state` | `planned` \| `active` \| `paused` \| `completed` \| `cancelled` | no | Where the project stands. `planned` hasn't started, `active` is under way, `paused` is on hold, and `completed` and `cancelled` are finished. It is separate from archiving, which hides a project. |
| `fields.estimate_scale` | `points` \| `fibonacci` \| `tshirt` \| `hours` | no | How the project sizes its items, and so which estimates its items and templates may take (`specs/data-model.md`, Rules). Existing estimates are kept. |
| `fields.method` | `scrum` \| `kanban` \| `relay` | no | How the project plans its work (`specs/data-model.md`, Rules). Changing it changes only what clients show first: statuses and features stay as they are. |
| `fields.description_md` | string | no | What the project is for. CommonMark plus GFM tables and task lists. (at most 20000 characters) |
| `fields.lead_actor_id` | string \| null (uuid) | no | The person or agent who leads the project, or null for none. Must be an active member of the workspace who can see the project. |
| `fields.team_id` | string \| null (uuid) | no | The team the project belongs to, or null for none. To move a project into or out of a team, the caller must be a member of that team, unless its role is `owner` or `admin`. When a `private` project leaves a team, the caller becomes a direct member so it keeps access. |
| `fields.features` | array of `cycles` \| `releases` \| `estimates` | no | Optional parts of the project that clients show. They never limit what the API accepts. Replaces the whole set. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.lead_invalid` | The new lead does not exist, is disabled, is not a member of the workspace or cannot see the project. |
| `team.not_found` | The team does not exist or the caller cannot see it. |
| `project.dates_invalid` | `target_on` would be before `starts_on`, after the change. |

## Effects

Events: `project.updated`, `project.member_added`.

The key cannot be changed in this version, so item references stay stable. Making a project `private` adds the actor's principal and the actor itself as project members when they are not members yet, the same way `createProject` does, with one `project.member_added` event for each, so the caller keeps access. It removes access for everyone else who is not a project member, an owner or an admin: they get an `access.revoked` for the project, derived at delivery (`specs/events.md`), and purge it.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields.
