# unlinkRequestItem (version 1)

Remove the link between a request and an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UnlinkRequestItemArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `item_id` | string (uuid) | yes | The item. |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the request, which needs `requests:read`, and the item, which needs `items:read`; one it may not see is reported as not found.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |
| `item.not_found` | The item does not exist or the actor cannot see it. |

## Effects

Removing a link that doesn't exist is applied without an event.

Events: `request.item_unlinked`.

## Concurrency

Commutative: unlinking twice has the same result as unlinking once.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
