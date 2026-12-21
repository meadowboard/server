# createProject (version 1)

Create a project with its method's default statuses.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateProjectArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | Id of the new project, a client-generated UUIDv7. |
| `key` | string | yes | Short project key used in item references such as `MDW-12`: 2–10 upper-case letters or digits, starting with a letter. Unique in the workspace. |
| `name` | string | yes | (1–200 characters) |
| `visibility` | `workspace` \| `private` \| `public` | no | `workspace`: every member. `private`: members added to the project. `public`: also readable without signing in. (default `workspace`) |
| `icon` | string \| null | no | One emoji shown next to the project name, possibly a sequence such as a flag or a skin-tone variant, or null for the default icon. Plain text is rejected with `mutation.args_invalid`. (default null) |
| `starts_on` | string \| null (date) | no | The planned start day, or null for none. |
| `target_on` | string \| null (date) | no | The planned day to finish, or null for none. Not before `starts_on`. |
| `state` | `planned` \| `active` \| `paused` \| `completed` \| `cancelled` | no | Where the project stands. `planned` hasn't started, `active` is under way, `paused` is on hold, and `completed` and `cancelled` are finished. It is separate from archiving, which hides a project. (default `active`) |
| `estimate_scale` | `points` \| `fibonacci` \| `tshirt` \| `hours` | no | How the project sizes its items, and so which estimates its items and templates may take (`specs/data-model.md`, Rules). (default `points`) |
| `method` | `scrum` \| `kanban` \| `relay` | no | How the project plans its work (`specs/data-model.md`, Rules). It decides the default features and statuses. (default `relay`) |
| `description_md` | string | no | What the project is for. Default: empty. (at most 20000 characters) |
| `lead_actor_id` | string \| null (uuid) | no | The person or agent who leads the project. Default: none. |
| `team_id` | string \| null (uuid) | no | The team the project belongs to. Default: none. The caller must be a member of the team, unless its role is `owner` or `admin`. |
| `features` | array of `cycles` \| `releases` \| `estimates` | no | Optional parts of the project that clients show. Default: the method's, `["cycles", "estimates"]` for `scrum` and `[]` for `kanban` and `relay`. |
| `status_ids` | object | no | Client-generated UUIDv7s for the default statuses, by category (`backlog`, `todo`, `in_progress`, `review`, `done`, `cancelled`; `review` only for `relay`; naming it for another method is `mutation.args_invalid`), so that later mutations, such as `createStatus` with `after_status_id` in the same change set, can refer to them. The server chooses the ids of categories left out. An id that is already taken is `mutation.id_conflict`, and a repeated id `mutation.args_invalid`, both with `detail` `/status_ids/<category>`. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.key_taken` | Another project, including an archived one, already uses the key. |
| `project.lead_invalid` | The lead does not exist or is disabled, or is a guest of the workspace and the project is not `public`. A lead of a `private` project becomes one of its members, like the creator. |
| `team.not_found` | The team does not exist or the caller cannot see it. |
| `project.dates_invalid` | `target_on` is before `starts_on`. |

## Effects

Events: `project.created`.

The project gets a copy of the default statuses, one per category except `review`, with server-generated ids unless `status_ids` names them. `relay` projects also get a review status, named by `status.review`, after the in-progress one. They are part of the `project.created` payload. A `private` project starts with the caller's principal as a member and, when an agent or app acts for that principal, the agent or app too, and the lead if one is given. No `project.member_added` events are recorded for them.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the project. The default statuses arrive with `project.created`; until then the project has none locally and items cannot be created in it offline.
