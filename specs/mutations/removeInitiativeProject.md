# removeInitiativeProject (version 1)

Take a project out of an initiative.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveInitiativeProjectArgs` in `specs/openapi/v1.yaml`. Initiatives are described in [`specs/initiatives.md`](../initiatives.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `initiative_id` | string (uuid) | yes | The initiative. |
| `project_id` | string (uuid) | yes | The project. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `initiative.not_found` | The initiative does not exist, or the actor is a guest. |
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |

## Effects

Events: `initiative.project_removed`, whose subject is the initiative with the project's id as its `project_id`, so only readers who can see the project receive it. A project that is not in the initiative is applied without an event.

Configuration change (`specs/config.md`): kind `initiative`, op `member`, reversible. Reverting puts the project back.

## Concurrency

Commutative.

## Optimistic client effect

None: initiatives are read through the API (`specs/initiatives.md`).
