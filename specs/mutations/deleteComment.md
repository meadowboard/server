# deleteComment (version 1)

Delete a comment.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | The comment. |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every item the args name; an item it may not see is reported as not found.

Actors with `items:propose` only, and agents or apps below the autonomy level for this mutation, get a proposal (`proposed`) instead.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist or the actor cannot see its item. |
| `comment.not_allowed` | The actor is neither the author nor a workspace admin. |

## Effects

Events: `comment.deleted`.

The author or a workspace admin may delete a comment. Deleting an already deleted comment is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the comment locally.
