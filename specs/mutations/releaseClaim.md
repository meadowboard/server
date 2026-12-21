# releaseClaim (version 1)

Release a claim on an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ReleaseClaimArgs` in `specs/openapi/v1.yaml`.

The holder releases its claim when it stops working on the item. A person can also take an item back from anyone, for example from an agent that is stuck.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed, and no autonomy level holds it back (see [Autonomy](README.md#autonomy)).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `item.claimed` | The caller is an agent or app, and another actor holds a claim that has not lapsed. |

## Effects

Events: `item.updated`.

Clears `claimed_by_actor_id` and `claim_expires_at`. Releasing an item without a claim is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Clear `claimed_by_actor_id` and `claim_expires_at`.
