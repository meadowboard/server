# eraseComment (version 1)

Erase the text of a deleted comment from the event log.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `EraseCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | The deleted comment. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners and admins. Anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment never existed. |
| `comment.not_deleted` | The comment still exists. Delete it first with [`deleteComment`](deleteComment.md). |
| `erasure.held` | A project the comment's item is or was in has an [erasure hold](setErasureHold.md). |

## Effects

Events: `comment.erased`, carrying the item id.

Erases what [`../erasure.md`](../erasure.md) lists: every text in the comment's events, the proposals about it and the workspace's export files. Its replies are comments of their own and are not erased with it. A comment that was deleted together with its item can be erased this way too, though erasing the item covers it. This can't be undone. Erasing again is applied without an event. An archived project doesn't prevent it.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. The comment is already gone from the local store.
