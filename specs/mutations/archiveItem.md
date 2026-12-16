# archiveItem (version 1)

Archive an item: put it away without deleting it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ArchiveItemArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item never existed or the actor cannot see it. |

## Effects

Events: `item.updated`, with `changes.archived_at` from `null` to the time of the change.

Archiving is the undoable way to put an item away; [`unarchiveItem`](unarchiveItem.md) restores it, and [`deleteItem`](deleteItem.md) remains for removing an item for good. An archived item keeps everything it has (fields, comments, attachments, links, children) and can still be read, found by id and changed. Lists leave it out by default: `POST /v1/items/query` returns it only with `include_archived`, and clients leave archived items out of their lists, boards and views unless asked. Its children are not archived with it. Archiving an archived item is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. Archiving does not take part in the three-way check of other mutations.

## Optimistic client effect

Set the item's `archived_at` to the local time.
