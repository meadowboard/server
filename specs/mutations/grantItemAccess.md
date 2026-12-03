# grantItemAccess (version 1)

Give an actor explicit access to a restricted item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `GrantItemAccessArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `actor_id` | string (uuid) | yes | A human, agent or app of the workspace. |

## Permissions

Scopes: `items:write`, `confidential:read`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the caller cannot see it. |
| `actor.not_found` | The actor does not exist or is disabled. |
| `item.confidential_not_allowed` | The caller is not an owner or admin and has no explicit access to the item. |

## Effects

Events: `item.access_granted`.

Explicit access lets the actor see the item while it is confidential or embargoed, provided its token has `confidential:read` (see `specs/permissions.md`). The access stays when the item stops being restricted. Granting existing access is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Add the actor to the item's access list.
