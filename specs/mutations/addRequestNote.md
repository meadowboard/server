# addRequestNote (version 1)

Add an internal note to a request. The contact never sees notes.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddRequestNoteArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `note_id` | string (uuid) | yes | Id of the new note, a client-generated UUIDv7. |
| `body_md` | string | yes | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–50000 characters) |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the request, which needs `requests:read`; one it may not see is reported as not found.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |

## Effects

The note's author is the actor. It doesn't change the request's state or `last_message_at`.

Events: `request.note_added`. It carries the note's id, never its text.

## Concurrency

Commutative: notes are kept in the order they arrive.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
