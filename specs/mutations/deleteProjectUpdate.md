# deleteProjectUpdate (version 1)

Delete a project update.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteProjectUpdateArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `update_id` | string (uuid) | yes | The update. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin`.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project_update.not_found` | The update does not exist or the actor cannot see its project. |
| `project_update.not_allowed` | The actor is neither the update's author nor a workspace owner or admin. |
| `project.archived` | The project is archived. |

## Effects

Events: `project_update.deleted`.

Deleting an update that was already deleted is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the update from what the client shows.
