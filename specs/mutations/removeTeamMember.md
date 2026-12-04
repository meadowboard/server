# removeTeamMember (version 1)

Remove a person or agent from a team.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveTeamMemberArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `team_id` | string (uuid) | yes | The team. |
| `actor_id` | string (uuid) | yes | The member to remove. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. Owners, admins and members of the team may use it; other callers are rejected with `permission.denied`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.not_found` | The team does not exist or the caller cannot see it. |

## Effects

Events: `team.member_removed`.

The actor keeps what it can see in other ways, such as a direct project membership. It gets `access.revoked` for projects it can no longer see. Removing an actor that is not a member is applied without an event. A team may end up with no members; owners and admins can still manage it.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the actor from the team's members.
