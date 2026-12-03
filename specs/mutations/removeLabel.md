# removeLabel (version 1)

Remove a label from an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveLabelArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `label_id` | string (uuid) | yes | A label of the item's project. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `label.not_in_project` | The label belongs to another project, or never existed. |

## Effects

Events: `item.updated`.

Adding a label the item already has, or removing one it does not have, is applied without an event. So is removing a label that has been deleted, since deleting it removed it from every item. The event records the set change as `payload.changes.label_ids: { "added": [...] }` or `{ "removed": [...] }`.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove `label_id` from the item's labels.
