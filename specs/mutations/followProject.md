# followProject (version 1)

Follow a project to be notified about its updates.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `FollowProjectArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | The project. |

## Permissions

Scopes: `projects:read`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |

## Effects

Events: `project.follow_changed`.

Overrides the automatic rule in `specs/notifications.md` (Following projects): the caller follows the project even if they don't lead it and aren't a member. The event is delivered only to the caller. Following a project already followed explicitly is applied without an event. Archived projects can be followed too.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the project's `following` to true for the caller.
