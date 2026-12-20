# unfollowProject (version 1)

Stop following a project's updates.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UnfollowProjectArgs` in `specs/openapi/v1.yaml`.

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

Overrides the automatic rule in `specs/notifications.md` (Following projects): the caller stops following the project even if they lead it or are a member. The event is delivered only to the caller. Unfollowing a project already unfollowed explicitly is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the project's `following` to false for the caller.
