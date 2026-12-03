# revokeItemAccess (version 1)

Take an actor's explicit access to an item away.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RevokeItemAccessArgs` in `specs/openapi/v1.yaml`.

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
| `item.confidential_not_allowed` | The caller is not an owner or admin and has no explicit access to the item. |

## Effects

Events: `item.access_revoked`.

An actor that can no longer see the item gets `access.revoked` for it when the event is delivered (`specs/events.md`). Creators and assignees keep access through those roles; revoking only removes the access-list entry. Revoking access that does not exist is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the actor from the item's access list.
