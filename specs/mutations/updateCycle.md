# updateCycle (version 1)

Rename a cycle or change its dates or goal.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateCycleArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `cycle_id` | string (uuid) | yes | The cycle. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–100 characters) |
| `fields.starts_on` | string (date) | no |  |
| `fields.ends_on` | string (date) | no |  |
| `fields.goal` | string | no | What the cycle sets out to achieve, in plain text. Surrounding whitespace is trimmed, and an empty string clears it. (at most 500 characters) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `cycle.not_found` | The cycle does not exist or the actor cannot see its project. |
| `cycle.dates_invalid` | The resulting `ends_on` is before `starts_on`. |

## Effects

Events: `cycle.updated`.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields.
