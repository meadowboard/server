# addContactMessage (version 1)

Add a message from the contact to their request, such as a reply to an email.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddContactMessageArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `message_id` | string (uuid) | yes | Id of the new message, a client-generated UUIDv7. |
| `body_md` | string | yes | What the contact wrote. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–50000 characters) |

## Permissions

Scopes: `requests:submit`. The actor must also be able to see the request (`specs/requests.md`, Who sees what), which needs `requests:read`; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |

## Effects

The message's author is the request's contact. A request that was `waiting` or `closed` becomes `open`: the contact wrote again, so the team owes an answer.

Events: `request.message_added`, and `request.updated` when the state changed.

## Concurrency

Commutative: messages are kept in the order they arrive.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
