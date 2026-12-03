# changeMemberRole (version 1)

Change a member's workspace role.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ChangeMemberRoleArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `actor_id` | string (uuid) | yes | The human actor. |
| `role` | `owner` \| `admin` \| `member` \| `guest` | yes |  |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans whose role is `owner` or `admin` may use it, and only owners may grant, change or remove the `owner` role. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `actor.not_found` | The actor does not exist or is not a human member of the workspace. |
| `member.last_owner` | The change would leave the workspace without an owner. |

## Effects

Events: `member.role_changed`.

The new role applies to the member's next request, including requests made by their agents and apps on their behalf. A member who can no longer see something gets `access.revoked` for it. Setting the current role is applied without an event.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the member's role.
