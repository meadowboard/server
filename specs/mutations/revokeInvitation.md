# revokeInvitation (version 1)

Withdraw a pending invitation.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RevokeInvitationArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `invitation_id` | string (uuid) | yes | The invitation. |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans whose role is `owner` or `admin` may use it, and only owners may grant, change or remove the `owner` role. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `invitation.not_found` | The invitation does not exist. |
| `invitation.already_accepted` | The invitation was accepted. Remove the member instead. |

## Effects

Events: `invitation.revoked`.

Revoking an invitation that is already revoked or expired is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the invitation from the local list.
