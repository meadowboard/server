# updateRelease (version 1)

Rename a release or change its description or dates.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateReleaseArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `release_id` | string (uuid) | yes | The release. |
| `fields` | object | yes | Only the fields to change. `null` clears a date. |
| `fields.name` | string | no | (1–100 characters) |
| `fields.description_md` | string | no | (at most 20000 characters) |
| `fields.starts_on` | string \| null (date) | no | Start day, or null to clear. |
| `fields.target_on` | string \| null (date) | no | Planned release day, or null to clear. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `release.not_found` | The release does not exist or the actor cannot see its project. |
| `release.name_taken` | Another release of the project has the new name, ignoring case. |
| `release.dates_invalid` | After the change, `target_on` would be before `starts_on`. |

## Effects

Events: `release.updated`, with only the fields that changed. A released release can still be edited.

## Concurrency

Last writer wins.

## Optimistic client effect

Set each given field on the local release.
