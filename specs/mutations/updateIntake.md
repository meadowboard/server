# updateIntake (version 1)

Change an intake.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateIntakeArgs` in `specs/openapi/v1.yaml`. Intakes are described in [`specs/intakes.md`](../intakes.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `intake_id` | string (uuid) | yes | The intake. |
| `fields` | object | yes | Only the fields to change. The project and the kind can't be changed. |
| `fields.name` | string | no | (1–100 characters) |
| `fields.key` | string | no | (1–40 characters, as in `createIntake`) |
| `fields.description_md` | string | no | (at most 5000 characters) |
| `fields.accepting` | boolean | no | |
| `fields.handler_actor_ids` | array of string (uuid) | no | Replaces the handlers. (at most 50) |
| `fields.reply_name` | string | no | `workspace` or `person`. |
| `fields.retention_days` | integer | no | (30–3650) |

## Permissions

Scopes: `projects:write`. The actor's role must be `owner` or `admin` (for an agent or app, the role of the person it acts for; an app acting for itself has the role `member`); anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `intake.not_found` | The intake does not exist or the actor cannot see its project. |
| `project.archived` | The intake's project is archived. |
| `intake.name_taken` | Another intake has this name (compared case-insensitively). |
| `intake.key_taken` | Another intake has this key. |
| `intake.handler_not_member` | A new handler is not an active person or agent of the workspace. |
| `intake.handler_cannot_see_project` | A new handler is a guest or cannot see the project. |

Handlers that were already on the list are not checked again, so removing one person never fails because another has left.

## Effects

Events: `intake.updated` with the changed fields as `changes`, `{from, to}` each. A change that changes nothing is applied without an event.

Configuration change (`specs/config.md`): kind `intake`, reversible. Reverting sets the changed fields back.

## Concurrency

Last writer wins, per field.

## Optimistic client effect

None: intakes are read through the API (`specs/intakes.md`).
