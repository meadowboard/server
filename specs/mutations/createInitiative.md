# createInitiative (version 1)

Create an initiative.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateInitiativeArgs` in `specs/openapi/v1.yaml`. Initiatives are described in [`specs/initiatives.md`](../initiatives.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `initiative_id` | string (uuid) | yes | Id of the new initiative, a client-generated UUIDv7. |
| `name` | string | yes | Plain text, trimmed. (1–100 characters) |
| `description_md` | string | no | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (at most 20000 characters, default empty) |
| `status` | `planned` \| `active` \| `completed` | no | (default `planned`) |
| `lead_actor_id` | string \| null (uuid) | no | An active actor of the workspace. Default: none. |
| `target_on` | string \| null (date) | no | The day it should be done. Default: none. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `initiative.name_taken` | Another initiative has this name (compared case-insensitively). |
| `initiative.limit_reached` | The workspace already has 500 initiatives. |
| `initiative.lead_not_member` | The lead is not an active actor of the workspace. |

## Effects

Events: `initiative.created`. The initiative starts without projects; add them with [`addInitiativeProject`](addInitiativeProject.md).

Configuration change (`specs/config.md`): kind `initiative`, reversible. Reverting deletes the initiative.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: initiatives are read through the API (`specs/initiatives.md`).
