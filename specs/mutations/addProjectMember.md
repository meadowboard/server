# addProjectMember (version 1)

Add an actor to a project's members.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddProjectMemberArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | The project. |
| `actor_id` | string (uuid) | yes | A human, agent or app of the workspace. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the caller cannot see it. |
| `actor.not_found` | The actor does not exist or is disabled. |

## Effects

Events: `project.member_added`.

Project members can see the project even when it is `private`, and guests see only projects they are members of (see `specs/permissions.md`). Owners, admins and existing members of the project may add members. Adding an existing member is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Add the actor to the project's members.
