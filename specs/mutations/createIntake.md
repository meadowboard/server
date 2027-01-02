# createIntake (version 1)

Create an intake: a way for people outside the workspace to reach a project's team.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateIntakeArgs` in `specs/openapi/v1.yaml`. Intakes are described in [`specs/intakes.md`](../intakes.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `intake_id` | string (uuid) | yes | Id of the new intake, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project that handles it. |
| `kind` | string | yes | `support` or `security`. Never changes. |
| `name` | string | yes | What outside people see. Plain text, trimmed. (1–100 characters) |
| `key` | string | yes | The intake's name in addresses. (1–40 characters: lowercase letters, digits and hyphens, starting and ending with a letter or digit) |
| `description_md` | string | no | What the intake is for. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (at most 5000 characters, default empty) |
| `accepting` | boolean | no | Whether it takes new submissions. (default `true`) |
| `handler_actor_ids` | array of string (uuid) | no | The people and agents who handle it, each at most once. (at most 50, default none) |
| `reply_name` | string | no | `workspace` or `person`. (default `workspace`) |
| `retention_days` | integer | no | Days a closed submission is kept. (30–3650, default 730) |

## Permissions

Scopes: `projects:write`. The actor's role must be `owner` or `admin` (for an agent or app, the role of the person it acts for; an app acting for itself has the role `member`); anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `intake.name_taken` | Another intake has this name (compared case-insensitively). |
| `intake.key_taken` | Another intake has this key. |
| `intake.limit_reached` | The workspace already has 50 intakes. |
| `intake.handler_not_member` | A handler is not an active person or agent of the workspace. |
| `intake.handler_cannot_see_project` | A handler is a guest or cannot see the project. |

## Effects

Events: `intake.created`.

Configuration change (`specs/config.md`): kind `intake`, reversible. Reverting deletes the intake.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: intakes are read through the API (`specs/intakes.md`).
