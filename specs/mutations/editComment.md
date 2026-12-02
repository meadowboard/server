# editComment (version 1)

Replace the body of a comment.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `EditCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | The comment. |
| `body_md` | string | yes | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–65536 characters) |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every item the args name; an item it may not see is reported as not found.

Actors with `items:propose` only, and agents or apps below the autonomy level for this mutation, get a proposal (`proposed`) instead.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist or the actor cannot see its item. |
| `comment.not_author` | Only the comment's author may edit it. |

## Effects

Events: `comment.edited`.

## Concurrency

Last writer wins: only the author can edit, so concurrent edits come from the author's own devices. `base` is ignored.

## Optimistic client effect

Replace the body and set `edited_at` to the local time.
