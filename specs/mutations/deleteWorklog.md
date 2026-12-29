# deleteWorklog (version 1)

Delete a worklog.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteWorklogArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `worklog_id` | string (uuid) | yes | The worklog. |

## Permissions

Scopes: `items:write`. The actor must be able to see the worklog's item. Only the worklog's actor, the person it was logged for, or a workspace owner or admin may delete it.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `worklog.not_found` | The worklog does not exist or the actor cannot see its item. |
| `worklog.not_allowed` | The actor is neither the worklog's actor, the person it was logged for, nor a workspace owner or admin. |
| `project.archived` | The item's project is archived. |

## Effects

Events: `worklog.deleted`, carrying the item id.

Deleting a worklog that was already deleted, or whose item was deleted, is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None: worklogs are not synced. Clients remove the worklog from what they show once the server confirms.
