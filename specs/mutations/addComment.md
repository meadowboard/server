# addComment (version 1)

Add a comment to an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | Id of the new comment, a client-generated UUIDv7. |
| `item_id` | string (uuid) | yes | The item. |
| `body_md` | string | yes | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–65536 characters) |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every item the args name; an item it may not see is reported as not found.

Actors with `items:propose` only, and agents or apps below the autonomy level for this mutation, get a proposal (`proposed`) instead.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |

## Effects

Events: `comment.created`.

The author is the actor; `on_behalf_of` is recorded from the request.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Append the comment with the actor as author.
