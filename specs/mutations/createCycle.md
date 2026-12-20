# createCycle (version 1)

Create a cycle (time box) in a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateCycleArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `cycle_id` | string (uuid) | yes | Id of the new cycle, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `name` | string | yes | (1–100 characters) |
| `starts_on` | string (date) | yes |  |
| `ends_on` | string (date) | yes |  |
| `goal` | string | no | What the cycle sets out to achieve, such as "Ship sign-in with passkeys", in plain text. Surrounding whitespace is trimmed. (at most 500 characters, default empty) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `cycle.dates_invalid` | `ends_on` is before `starts_on`. |

## Effects

Events: `cycle.created`.

Dates are calendar dates without a time zone; a cycle includes both days. Cycles of a project may overlap.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the cycle.
