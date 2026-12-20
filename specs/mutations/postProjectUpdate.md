# postProjectUpdate (version 1)

Post an update on how a project is going.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `PostProjectUpdateArgs` in `specs/openapi/v1.yaml`.

A project update is a short post with a health: `on_track`, `at_risk` or `off_track`. People and agents post them to say what happened and what comes next, and the project's latest update is its current health. `GET /v1/projects/{projectId}/updates` lists them, newest first, `GET /v1/projects/{projectId}` returns the newest as `latest_update` (null when there is none), and `GET /v1/projects` returns the newest update of each listed project in `latest_updates`, so a client shows the health without a second request. Deleting the newest update makes the one before it current again.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `update_id` | string (uuid) | yes | Id of the new update, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `health` | string | yes | `on_track`, `at_risk` or `off_track`. |
| `body_md` | string | yes | What happened and what comes next. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (1–20000 characters, not only whitespace) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |

## Effects

Events: `project_update.posted`.

The author is the actor; `on_behalf_of` is recorded from the request. Updates are not edited: to correct one, delete it with [`deleteProjectUpdate`](deleteProjectUpdate.md) and post again.

Project updates are not part of the sync snapshot. Clients read them with `GET /v1/projects/{projectId}/updates` and use `project_update.*` events on the stream as a hint to refresh.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: clients show the update once the server confirms it.
