# setErasureHold (version 1)

Forbid erasing content of a project, or allow it again.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetErasureHoldArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | string (uuid) | yes | The project. |
| `held` | boolean | yes | `true` sets the hold, `false` releases it. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners. Anyone else, admins included, is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist. |

## Effects

Events: `project.erasure_hold_changed`, delivered only to owners and admins.

While the hold is set, [`eraseItem`](eraseItem.md), [`eraseComment`](eraseComment.md), [`eraseDocument`](eraseDocument.md) and [`eraseProjectUpdate`](eraseProjectUpdate.md) are rejected with `erasure.held` for everything that is or was in the project, and [`erasePerson`](erasePerson.md) for everyone who did anything in it ([`../erasure.md`](../erasure.md), Holds). Nothing else changes: items, comments, documents and updates can still be edited and deleted. Setting a hold that is set, or releasing one that isn't, is applied without an event. An archived project can be held and released too.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. Holds are not part of the sync data; read them with `GET /v1/erasure-holds`.
