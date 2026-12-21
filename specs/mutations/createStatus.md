# createStatus (version 1)

Add a status to a project's workflow.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateStatusArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `status_id` | string (uuid) | yes | Id of the new status, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `name` | string | yes | (1–100 characters) |
| `wip_limit` | integer \| null | no | How many items the status should hold at most, or null for no limit (`specs/data-model.md`, Rules). (1–999, default null) |
| `category` | `backlog` \| `todo` \| `in_progress` \| `review` \| `done` \| `cancelled` | yes |  |
| `after_status_id` | string \| null (uuid) | no | Place it after this status of the project, or null to place it first. Default: last. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `status.name_taken` | The project already has a status with this custom name, compared ignoring case. Default statuses, which have no custom name, never clash. |
| `status.anchor_not_found` | `after_status_id` is not a status of the project. |

## Effects

Events: `status.created`, `status.updated`.

Only the order of `position`s matters. Placing the new status renumbers the project's statuses to `0, 1, 2, …` in order, and every status whose position changes gets a `status.updated` event with `changes.position`. After a `deleteStatus` left a gap, that can include statuses before the new one.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the status at the given position.
