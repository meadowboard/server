# resolveComment (version 1)

Mark a comment's thread resolved: the question was answered or the point was handled.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ResolveCommentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | A top-level comment. Its replies are part of its thread. |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Anyone who may comment on the item may resolve a thread on it, not only its author. Guests may resolve threads on items they can see.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist, the actor cannot see its item, or its project is archived. |
| `comment.not_top_level` | The comment is a reply. Resolve the comment it replies to. |

## Effects

Events: `comment.resolved`. Sets the comment's `resolved_at` to now and `resolved_by_actor_id` to the caller, and increments its `version`. Resolving a thread that is already resolved is applied without an event and keeps who resolved it first.

Replying to a resolved thread, editing it or reacting to it doesn't open it again; use [`unresolveComment`](unresolveComment.md).

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. When one person resolves a thread while another opens it, the one the server applies last wins.

## Optimistic client effect

If the comment is not resolved, set `resolved_at` to the client's current time and `resolved_by_actor_id` to the caller. The event replaces both with the server's values.
