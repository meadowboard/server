# claimItem (version 1)

Claim an item while working on it, or renew one's own claim.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ClaimItemArgs` in `specs/openapi/v1.yaml`.

A claim says who is working on an item right now, so that two agents never take the same item. It holds for a lease and lapses unless the holder renews it by claiming again. A claim changes nothing else about the item: its status, assignee and fields stay as they are.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `lease_minutes` | integer | no | How long the claim holds unless it is renewed. (1–240, default 30) |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed, and no autonomy level holds it back: a claim changes nothing about the work (see [Autonomy](README.md#autonomy)).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `item.archived` | The item is archived. |
| `item.claimed` | Another actor holds a claim on the item that has not lapsed. |

## Effects

Events: `item.updated`.

Sets `claimed_by_actor_id` to the caller and `claim_expires_at` to the server's time plus the lease. A claim whose `claim_expires_at` has passed is free: anyone may claim the item, and the server does not clear the lapsed claim by itself. The event's `changes` always hold `claim_expires_at`, and `claimed_by_actor_id` when the holder changes.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. Two claims race under the item's row lock: the first wins and the second is rejected with `item.claimed`.

## Optimistic client effect

Set `claimed_by_actor_id` to the caller and `claim_expires_at` to the device's time plus the lease. The server's time replaces it when the mutation is confirmed.
