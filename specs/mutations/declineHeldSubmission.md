# declineHeldSubmission (version 1)

Decline a held submission. It is deleted and never reaches the inbox, and its sender isn't told.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeclineHeldSubmissionArgs` in `specs/openapi/v1.yaml`. Held submissions are described in [`specs/requests.md`](../requests.md#held-submissions).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `held_submission_id` | string (uuid) | yes | The held submission. |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the intake's requests, which needs `requests:read`; a submission it may not see is reported as not found.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `held_submission.not_found` | It does not exist, was already decided, expired, or the actor cannot see it. |

## Effects

Events: `held_submission.declined`, with the intake's id and nothing the sender wrote.

## Concurrency

Declining twice fails the second time with `held_submission.not_found`.

## Optimistic client effect

None.
