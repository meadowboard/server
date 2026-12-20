# addReaction (version 1)

React to a comment with an emoji.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddReactionArgs` in `specs/openapi/v1.yaml`.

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
| `comment.reaction_limit_reached` | The comment already has 20 different emoji and this is a new one. Reacting with one of those 20 is still allowed. |

## Effects

Events: `comment.reaction_added`. Adds the caller to the emoji's `actor_ids` in the comment's `reactions`, last. A new emoji goes last in `reactions`, which is ordered by each emoji's earliest reaction still present. Reacting again with the same emoji is applied without an event.

Reactions don't notify anyone and don't make the caller watch the item.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. Each person's reactions are their own, so concurrent reactions never overwrite each other.

## Optimistic client effect

Add the caller to the emoji in the comment's `reactions`, appending the emoji if it is new.
