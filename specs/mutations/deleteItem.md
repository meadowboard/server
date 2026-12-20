# deleteItem (version 1)

Delete an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteItemArgs` in `specs/openapi/v1.yaml`.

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

Events: `item.deleted`, `item.updated`.

The delete is permanent. The item's comments, attachments, worklogs, label assignments, links and proposals (open or decided) are deleted with it, without events of their own; clients drop them when they receive `item.deleted`, and agent statistics no longer count those proposals. Its children stay and lose their parent (each gets an `item.updated` event). `item.deleted` is a tombstone that carries no content. Deleting an item that is already deleted is applied without an event, so two clients that both deleted it offline agree; the server recognises it by its `item.deleted` tombstone. `base` is not checked in that case.

## Concurrency

Conflicts if someone else changed the item after `base.item_version`: its fields, status, assignee, labels, custom fields, confidentiality or its own links, that is, any change that raises its version. New comments and attachments, links from other items and access grants do not raise the version and do not cause a conflict. Without `base` the delete always applies.

## Optimistic client effect

Remove the item, its comments, attachments, labels, links and proposals from the local store, and clear the parent of its children.
