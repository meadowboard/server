# unarchiveItem (version 1)

Restore an archived item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UnarchiveItemArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**, as for [`archiveItem`](archiveItem.md). See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item never existed or the actor cannot see it. |

## Effects

Events: `item.updated`, with `changes.archived_at` from the time it was archived to `null`.

The item shows in lists again, in the place its `rank` gives it. Restoring an item that is not archived is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the item's `archived_at` to `null`.
