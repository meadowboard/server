# submitRequest (version 1)

Submit a new request through an intake, with its first message from the contact.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SubmitRequestArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | Id of the new request, a client-generated UUIDv7. |
| `message_id` | string (uuid) | yes | Id of its first message, a client-generated UUIDv7. |
| `intake_id` | string (uuid) | yes | The intake it comes through. |
| `contact` | object | yes | Who sent it. |
| `contact.email` | string (email) | yes | Their address. The contact with this address is used, or created when there is none (compared case-insensitively). (at most 320 characters) |
| `contact.display_name` | string | no | Their name. Used only when the contact is created. (1–100 characters) |
| `contact.locale` | string | no | The language they write in, a BCP 47 tag. Used only when the contact is created. (at most 35 characters) |
| `subject` | string | yes | Plain text, trimmed. (1–200 characters) |
| `body_md` | string | yes | What they wrote. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–50000 characters) |
| `channel` | string | no | How it arrived: `email`, `form` or `api`. Only a contact uses `form`, and a contact always does. (default `api`) |
| `sender_authenticated` | boolean | no | For email: whether SPF or DKIM passed for the domain of the From address. (default `false` for `email`, `true` for `api`) |

Whoever submits a request vouches for the contact's address: an email app after checking the message's authentication, or a person who took the request by phone.

## Permissions

Scopes: `requests:submit`. The actor must be able to see the intake (`specs/intakes.md`); one it may not see is reported as not found. Guests cannot use it.

A contact submits for themselves from the support pages (`specs/support-pages.md`). They need no scope and may use any intake, but only with their own address as `contact.email`: another address is rejected with `permission.denied`. Their submissions count as authenticated and their channel is `form`, whatever the args say.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `intake.not_found` | The intake does not exist or the actor cannot see it. |
| `intake.not_accepting` | The intake doesn't take new submissions. |

## Effects

The submission is held instead, or dropped for a blocked contact, as [`specs/requests.md`](../requests.md#held-submissions) describes. Holding or dropping writes no event, and the result is `applied` either way.

The request starts in state `new`, numbered with the workspace's next request number, with `received_at` the time the server received it.

Events: `request.submitted`, then `request.message_added` for the first message. Neither carries the subject, the message or the contact's address.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
