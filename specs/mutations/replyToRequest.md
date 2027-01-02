# replyToRequest (version 1)

Reply to a request's contact.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ReplyToRequestArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `message_id` | string (uuid) | yes | Id of the new message, a client-generated UUIDv7. |
| `body_md` | string | yes | What the contact will read. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–50000 characters) |
| `state` | string | no | The request's state after the reply: `open`, `waiting` (for the contact) or `closed`. (default `waiting`) |

## Permissions

Scopes: `requests:reply`. The actor must also be able to see the request (`specs/requests.md`, Who sees what), which needs `requests:read`; one it may not see is reported as not found.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |

## Effects

The message's direction is `out` and its author is the actor. The server itself doesn't deliver it: the app that brought the request in, such as an email app, sends it when it sees `request.message_added` with direction `out`.

Events: `request.message_added`, and `request.updated` when the state changed.

## Concurrency

Commutative: messages are kept in the order they arrive, and the last reply sets the state.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
