# setRequestState (version 1)

Change a request's state: open it, mark it as waiting for the contact, or close it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetRequestStateArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `state` | string | yes | `open`, `waiting` or `closed`. A request never goes back to `new`. |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the request, which needs `requests:read`; one it may not see is reported as not found.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |

## Effects

Closing sets `closed_at` to now. Reopening keeps it, as the time the request was last closed. Setting the state it already has is applied without an event.

Events: `request.updated`.

## Concurrency

Last writer wins.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
