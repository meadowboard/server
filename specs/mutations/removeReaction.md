# removeReaction (version 1)

Take back the caller's emoji reaction on a comment.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveReactionArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `comment_id` | string (uuid) | yes | The comment. |
| `emoji` | string | yes | One emoji, possibly a sequence such as a skin-tone variant, a family, a flag or a keycap (1–64 bytes). Plain text, spaces and control characters are rejected with `mutation.args_invalid`. Clients send the emoji as the person picked it and compare emoji byte for byte. |

## Permissions

Scopes: `comments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests may react on items they can see.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

A reaction is always the caller's own: there is no way to add or remove someone else's.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `comment.not_found` | The comment does not exist, the actor cannot see its item, or its project is archived. |

## Effects

Events: `comment.reaction_removed`. Removes the caller from the emoji's `actor_ids`, and the emoji from `reactions` when no one is left. `reactions` is ordered by each emoji's earliest reaction still present, so an emoji can move back when its first reaction is removed. Removing a reaction the caller doesn't have is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. Each person's reactions are their own, so concurrent reactions never overwrite each other.

## Optimistic client effect

Remove the caller from the emoji in the comment's `reactions`, and drop the emoji when its `actor_ids` is empty.
