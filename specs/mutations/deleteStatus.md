# deleteStatus (version 1)

Delete a status and move its items to another one.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteStatusArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `status_id` | string (uuid) | yes | The status to delete. |
| `replacement_status_id` | string (uuid) | no | Status of the same project that its items move to. Default: the first other status of the same category, or for the last `review` status the first `in_progress` status. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `status.not_found` | The status does not exist or the actor cannot see its project. |
| `status.last_in_category` | It is the only status of its category, and the category is not `review`. |
| `status.not_in_project` | The replacement does not exist, belongs to another project, or is the status being deleted. |

## Effects

Events: `status.deleted`, `item.updated`.

Each moved item gets an `item.updated` event, then `status.deleted` is emitted. The moved items keep their `status_changed_at`.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Move the status's items to the replacement, then remove the status.
