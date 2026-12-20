# addComment (version 1)

Add a comment to an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | Id of the new comment, a client-generated UUIDv7. |
| `item_id` | string (uuid) | yes | The item. |
| `parent_comment_id` | string (uuid) or null | no | The comment this one replies to: a top-level comment on the same item. Replies are one level deep, so a reply to a reply names the top-level comment instead. |
| `body_md` | string | yes | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–65536 characters) |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `comment.not_found` | `parent_comment_id` names a comment that does not exist or that the actor cannot see. |
| `comment.parent_invalid` | `parent_comment_id` names a comment on another item, or a reply. |

## Effects

Events: `comment.created`.

The author is the actor; `on_behalf_of` is recorded from the request.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Append the comment with the actor as author, under its parent when it is a reply.
