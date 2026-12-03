# removeMember (version 1)

Remove a person from the workspace.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveMemberArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `actor_id` | string (uuid) | yes | The human actor. |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans whose role is `owner` or `admin` may use it, and only owners may grant, change or remove the `owner` role. Agents and apps are rejected with `permission.denied`. A member may always remove themselves.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `actor.not_found` | The actor does not exist or is not a human. A human who is not (or no longer) a member is removed without an event. |
| `member.last_owner` | The person is the workspace's last owner. |

## Effects

Events: `member.removed`, `actor.disabled`.

Any member may remove themselves, unless they are the last owner. An owner may only be removed by an owner or by themselves. The person's human actor stays, so history keeps its author, but it is disabled (`actor.disabled`), their sessions on the workspace end, and tokens acting on their behalf stop working. Agents they own stop working until an admin gives them a new owner with `updateAgent`. Removing someone who is not a member is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the member from the local member list.
