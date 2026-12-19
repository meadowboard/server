# deleteInitiative (version 1)

Delete an initiative. Its projects are not changed.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteInitiativeArgs` in `specs/openapi/v1.yaml`. Initiatives are described in [`specs/initiatives.md`](../initiatives.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `initiative_id` | string (uuid) | yes | The initiative. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `initiative.not_found` | The initiative does not exist and never did, or the actor is a guest. |

## Effects

Events: `initiative.deleted`. Deleting an initiative that is already deleted is applied without an event.

Configuration change (`specs/config.md`): kind `initiative`, reversible. Reverting creates the initiative again with the same id and values and puts its projects back (those the reverting person can see).

## Concurrency

Commutative: deleting twice has the same result as deleting once.

## Optimistic client effect

None: initiatives are read through the API (`specs/initiatives.md`).
