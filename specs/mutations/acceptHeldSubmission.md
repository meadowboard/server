# acceptHeldSubmission (version 1)

Let a held submission in: it becomes the request or message it would have been.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AcceptHeldSubmissionArgs` in `specs/openapi/v1.yaml`. Held submissions are described in [`specs/requests.md`](../requests.md#held-submissions).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `held_submission_id` | string (uuid) | yes | The held submission. |
| `trust_sender` | boolean | no | Also trust its contact, so their email isn't held as unauthenticated again. (default `false`) |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the intake's requests (`specs/requests.md`, Who sees what), which needs `requests:read`; a submission it may not see is reported as not found.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `held_submission.not_found` | It does not exist, was already decided, expired, or the actor cannot see it. |

## Effects

A new request is created with the held submission's ids and its `received_at`, and its contact is created when there is none; a message is added to its request, which reopens a `waiting` or `closed` one. The intake's limits don't apply again, and the intake needn't still be accepting. The held submission is deleted. If the request it would add to no longer exists or the actor can't see it, the submission is rejected as not found.

Events: those of [`submitRequest`](submitRequest.md) or [`addContactMessage`](addContactMessage.md), with the actor as the one who let it in. Trusting the sender writes no event of its own.

## Concurrency

Accepting twice fails the second time with `held_submission.not_found`.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
