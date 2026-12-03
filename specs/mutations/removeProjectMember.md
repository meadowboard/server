# removeProjectMember (version 1)

Remove an actor from a project's members.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveProjectMemberArgs` in `specs/openapi/v1.yaml`.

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
| `project.last_member` | The actor is the last member of a `private` project. |

## Effects

Events: `project.member_removed`.

Owners, admins and members of the project may remove members, including themselves. An actor that can no longer see the project gets `access.revoked` for it when the event is delivered (`specs/events.md`). Removing a non-member is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the actor from the project's members.
