# deleteTeam (version 1)

Delete a team that has no projects.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteTeamArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `team_id` | string (uuid) | yes | The team. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. Owners, admins and members of the team may use it; other callers are rejected with `permission.denied`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level. MCP marks it destructive.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.not_found` | The team does not exist or the caller cannot see it. |
| `team.has_projects` | A project, archived or not, still belongs to the team. Move its projects out with `updateProject` first. |

## Effects

Events: `view.deleted` for each view scoped to the team, then `team.deleted`. The memberships and views go with the team.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the team.
