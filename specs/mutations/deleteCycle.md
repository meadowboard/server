# deleteCycle (version 1)

Delete a cycle and take its items out of it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteCycleArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `cycle_id` | string (uuid) | yes | The cycle. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `cycle.not_found` | The cycle does not exist or the actor cannot see its project. |

## Effects

Events: `cycle.deleted`.

`cycle.deleted` implies clearing the cycle of every item in it; no per-item events are emitted and item versions do not change. Deleting a deleted cycle is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the cycle and clear `cycle_id` on every local item in it, without changing their `version`.
