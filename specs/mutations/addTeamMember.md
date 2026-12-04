# addTeamMember (version 1)

Add a person or agent to a team.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddTeamMemberArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `team_id` | string (uuid) | yes | The team. |
| `actor_id` | string (uuid) | yes | An active human, agent or app of the workspace. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. Owners, admins and members of the team may use it; other callers are rejected with `permission.denied`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.not_found` | The team does not exist or the caller cannot see it. |
| `actor.not_found` | The actor does not exist or is disabled. |

## Effects

Events: `team.member_added`.

Members of a team see its projects as project members do, including `private` ones, and a guest in a team sees the team and its projects (see [`../permissions.md`](../permissions.md)). Adding an existing member is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Add the actor to the team's members.
