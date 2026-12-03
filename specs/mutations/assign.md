# assign (version 1)

Assign an item to an actor, or unassign it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AssignArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `assignee_actor_id` | string \| null (uuid) | yes | The new assignee (human, agent or app), or null to unassign. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `assignee.not_member` | The assignee is not an actor of the workspace, or is disabled. |
| `assignee.cannot_see_item` | The assignee may not see the item: its project is not visible to them, or the item is confidential or embargoed and they lack `confidential:read`. Agents and apps are judged by the scopes they were granted. |

## Effects

Events: `item.updated`.

## Concurrency

Conflicts if `assignee_actor_id` changed after `base.item_version`.

## Optimistic client effect

Set `assignee_actor_id`.
