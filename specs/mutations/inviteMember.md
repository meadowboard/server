# inviteMember (version 1)

Invite a person to the workspace by email.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `InviteMemberArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `invitation_id` | string (uuid) | yes | Id of the new invitation, a client-generated UUIDv7. |
| `email` | string (email) | yes | Compared case-insensitively. (at most 320 characters) |
| `role` | `owner` \| `admin` \| `member` \| `guest` | yes |  |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans whose role is `owner` or `admin` may use it, and only owners may grant, change or remove the `owner` role. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `member.already_member` | A member of the workspace already has this email address. |
| `invitation.already_pending` | A pending invitation for this email address exists. Revoke it first to change the role. |

## Effects

Events: `invitation.created`.

The server emails the person a link to the workspace's sign-in page, when it can (`specs/members.md`). The invitation expires after 14 days. It is accepted when the person signs in with that email address (`specs/auth.md`), which writes `invitation.accepted`, `actor.created` for a new human actor and `member.added`.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Add the invitation to the local list of pending invitations.
