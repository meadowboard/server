# linkRequestItem (version 1)

Link a request to an item that tracks the work it needs, such as the bug it reports. Many requests can link to the same item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `LinkRequestItemArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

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
| `request.item_limit_reached` | The request already links to 20 items. |

## Effects

Linking an item that is already linked is applied without an event. The link goes away when the item is deleted.

Events: `request.item_linked`. Its subject is the request, so only those who may see the request receive it.

## Concurrency

Commutative: linking twice has the same result as linking once.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
