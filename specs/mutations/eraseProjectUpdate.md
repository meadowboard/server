# eraseProjectUpdate (version 1)

Erase the text of a deleted project update from the event log.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `EraseProjectUpdateArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `update_id` | string (uuid) | yes | The deleted update. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners and admins. Anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project_update.not_found` | The update never existed. |
| `project_update.not_deleted` | The update still exists. Delete it first with [`deleteProjectUpdate`](deleteProjectUpdate.md). |
| `erasure.held` | The update's project has an [erasure hold](setErasureHold.md). |

## Effects

Events: `project_update.erased`.

Erases what [`../erasure.md`](../erasure.md) lists: the body of the update in the event log, also where a notification carries a copy, and the workspace's export files. Its health stays. This can't be undone. Erasing again is applied without an event. An archived project doesn't prevent it.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. The update is already gone from what clients show.
