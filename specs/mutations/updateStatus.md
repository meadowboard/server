# updateStatus (version 1)

Rename, recategorise or reorder a status, or change its limit.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateStatusArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `status_id` | string (uuid) | yes | The status. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | A custom name. It replaces the translated default name for every locale. (1–100 characters) |
| `fields.wip_limit` | integer \| null | no | How many items the status should hold at most, or null for no limit (`specs/data-model.md`, Rules). (1–999) |
| `fields.category` | `backlog` \| `todo` \| `in_progress` \| `review` \| `done` \| `cancelled` | no |  |
| `fields.after_status_id` | string \| null (uuid) | no | Move it after this status of the project, or null to move it first. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `status.not_found` | The status does not exist or the actor cannot see its project. |
| `status.name_taken` | The project already has a status with this custom name, compared ignoring case. Default statuses, which have no custom name, never clash. |
| `status.last_in_category` | Changing the category would leave the old category without a status, and the old category is not `review`. |
| `status.anchor_not_found` | `after_status_id` is not a status of the project. |

## Effects

Events: `status.updated`.

Every project keeps at least one status in each category, because moving items between projects maps statuses by category. Moving a status with `after_status_id` can change the positions of other statuses; each of them gets its own `status.updated` event with `changes.position`.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields and reorder locally.
