# setStatus (version 1)

Move an item to another status of its project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetStatusArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `status_id` | string (uuid) | yes | A status of the item's project. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `status.not_in_project` | The status does not exist (for example, it was deleted) or belongs to another project. |

## Effects

Events: `item.updated`, and for a recurring item also `item.created` and `item.access_granted`.

The item's `status_changed_at` becomes the time of the change, and `item.updated` carries it in `changes` with `status_id`. Setting the status the item already has is applied without an event. Moving a recurring item into a `done` or `cancelled` status creates its next occurrence (see [setItemRecurrence](setItemRecurrence.md#the-next-occurrence)).

## Concurrency

Conflicts if `status_id` changed after `base.item_version`.

## Optimistic client effect

Set `status_id`, and set `status_changed_at` to the current time.
