# deleteComment (version 1)

Delete a comment.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | The comment. |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist or the actor cannot see its item. |
| `comment.not_allowed` | The actor is neither the author nor a workspace admin. |

## Effects

Events: `comment.deleted`.

The author or a workspace admin may delete a comment. Deleting a comment also deletes its replies, whoever wrote them: each reply gets its own `comment.deleted`, oldest first, before the comment's. Deleting an already deleted comment, or one whose item was deleted, is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the comment and its replies locally.
