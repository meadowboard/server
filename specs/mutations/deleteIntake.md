# deleteIntake (version 1)

Delete an intake. To stop new submissions but keep the intake, set `accepting` to `false` with [`updateIntake`](updateIntake.md) instead.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteIntakeArgs` in `specs/openapi/v1.yaml`. Intakes are described in [`specs/intakes.md`](../intakes.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `intake_id` | string (uuid) | yes | The intake. |

## Permissions

Scopes: `projects:write`. The actor's role must be `owner` or `admin` (for an agent or app, the role of the person it acts for; an app acting for itself has the role `member`); anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `intake.not_found` | The intake does not exist, has never existed, or the actor cannot see its project. |
| `project.archived` | The intake's project is archived. |
| `intake.has_requests` | Requests came through the intake. Stop it accepting new ones instead. |

## Effects

Events: `intake.deleted`. Deleting an intake that is already deleted is applied without an event.

Configuration change (`specs/config.md`): kind `intake`, reversible. Reverting creates the intake again with the same id and values.

## Concurrency

Commutative: deleting twice has the same result as deleting once.

## Optimistic client effect

None: intakes are read through the API (`specs/intakes.md`).
