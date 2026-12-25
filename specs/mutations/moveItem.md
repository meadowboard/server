# moveItem (version 1)

Move an item to another project, or to another position in the ordering.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `MoveItemArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `project_id` | string (uuid) | no | Target project. Omit to stay in the current project. |
| `after_item_id` | string \| null (uuid) | no | Place the item directly after this item of the target project, or null to place it first. Omit to keep the position (within a project) or to place it last (when moving to another project). |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `project.not_found` | The target project does not exist or the actor cannot see it. |
| `project.archived` | The target project is archived. |
| `item.anchor_not_found` | `after_item_id` is not an item of the target project. |
| `mutation.args_invalid` | Neither `project_id` nor `after_item_id` is given. |

## Effects

Events: `item.updated`.

At least one of `project_id` and `after_item_id` must be given. The server computes the final `rank`.

When the project changes, the server:

- maps the status to the target project's first status of the same category (see `specs/data-model.md`), and sets `status_changed_at` to the time of the move;
- removes the item's labels and clears its cycle and release, since they belong to the old project;
- clears the item's parent, and clears the parent of its children, which stay in the old project (each child gets its own `item.updated` event);
- assigns a new `number` in the target project. Links to other items are kept;
- clears the assignee when the assignee could not see the item in the target project, for example a `private` project they are not a member of. An item may only be assigned to someone who can see it (see `assign`).

The actor needs `items:write` on both projects. All changes to the moved item are in one `item.updated` event.

## Concurrency

Conflicts if `project_id` changed after `base.item_version`. Reordering alone never conflicts.

## Optimistic client effect

Set `project_id` and a local `rank` between the anchor and its successor. When the project changes, also apply the status, label, cycle, release and parent rules from Effects, keep the assignee (the server clears it if needed), and mark `number` as pending.
