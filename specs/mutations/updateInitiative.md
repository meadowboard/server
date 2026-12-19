# updateInitiative (version 1)

Change an initiative.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateInitiativeArgs` in `specs/openapi/v1.yaml`. Initiatives are described in [`specs/initiatives.md`](../initiatives.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `initiative_id` | string (uuid) | yes | The initiative. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–100 characters) |
| `fields.description_md` | string | no | (at most 20000 characters) |
| `fields.status` | `planned` \| `active` \| `completed` | no | |
| `fields.lead_actor_id` | string \| null (uuid) | no | |
| `fields.target_on` | string \| null (date) | no | |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `initiative.not_found` | The initiative does not exist, or the actor is a guest. |
| `initiative.name_taken` | Another initiative has this name (compared case-insensitively). |
| `initiative.lead_not_member` | The new lead is not an active actor of the workspace. |

## Effects

Events: `initiative.updated`, with the changed fields. A change that changes nothing is applied without an event.

Configuration change (`specs/config.md`): kind `initiative`, reversible. Reverting puts the changed fields back.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

None: initiatives are read through the API (`specs/initiatives.md`).
