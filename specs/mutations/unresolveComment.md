# unresolveComment (version 1)

Open a resolved comment thread again.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UnresolveCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | A top-level comment. |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Anyone who may comment on the item may open a thread again. Guests may do so on items they can see.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist, the actor cannot see its item, or its project is archived. |
| `comment.not_top_level` | The comment is a reply. |

## Effects

Events: `comment.unresolved`. Clears the comment's `resolved_at` and `resolved_by_actor_id`, and increments its `version`. Opening a thread that isn't resolved is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. When one person resolves a thread while another opens it, the one the server applies last wins.

## Optimistic client effect

Set `resolved_at` and `resolved_by_actor_id` to `null`.
