# eraseItem (version 1)

Erase the text of a deleted item from the event log.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `EraseItemArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The deleted item. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners and admins. Anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item never existed. |
| `item.not_deleted` | The item still exists. Delete it first with [`deleteItem`](deleteItem.md). |
| `erasure.held` | A project the item is or was in has an [erasure hold](setErasureHold.md). |

## Effects

Events: `item.erased`, which carries no content.

Erases what [`../erasure.md`](../erasure.md) lists: every text in the item's events, the proposals about it and the workspace's export files. Erasing an item also erases its comments, attachments, worklogs and proposals. This can't be undone. Erasing again is applied without an event. An archived project doesn't prevent it.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. The item is already gone from the local store.
