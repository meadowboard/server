# updateProject (version 1)

Rename a project or change its visibility.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateProjectArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | The project. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–200 characters) |
| `fields.visibility` | `workspace` \| `private` \| `public` | no | `workspace`: every member. `private`: members added to the project. `public`: also readable without signing in. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project.

This mutation cannot be proposed. Agents and apps need autonomy level `auto` to use it; below that they are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |

## Effects

Events: `project.updated`.

The key cannot be changed in this version, so item references stay stable. Making a project `private` removes access for actors who are not project members: they get `access.revoked` for the project and purge it.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields.
