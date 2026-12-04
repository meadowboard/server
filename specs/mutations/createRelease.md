# createRelease (version 1)

Create a release in a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateReleaseArgs` in `specs/openapi/v1.yaml`.

A release is a named delivery of a project, such as a version (`1.4`) or a launch (`Spring launch`). Items are planned for a release through their `release_id`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `release_id` | string (uuid) | yes | Id of the new release, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `name` | string | yes | Unique in the project, ignoring case, such as 1.4 or Spring launch. (1–100 characters) |
| `description_md` | string | no | CommonMark plus GFM tables and task lists. Default: empty. (at most 20000 characters) |
| `starts_on` | string \| null (date) | no | When work on the release starts. Default: none. |
| `target_on` | string \| null (date) | no | The planned release day, not before starts_on. Default: none. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `release.name_taken` | Another release of the project has the same name, ignoring case. |
| `release.dates_invalid` | `target_on` is before `starts_on`. |

## Effects

Events: `release.created`.

A new release is unreleased (`released_at` is null). Dates are calendar dates without a time zone.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the release.
