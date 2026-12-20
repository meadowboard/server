# addLabel (version 1)

Add a label to an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddLabelArgs` in `specs/openapi/v1.yaml`.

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
| `label.not_in_project` | The label belongs to another project. |
| `label.not_found` | The label does not exist. |
| `label.is_group` | The label is a group; pick a label in it. |

## Effects

Events: `item.updated`.

Adding a label the item already has, or removing one it does not have, is applied without an event. The event records the set change as `payload.changes.label_ids: { "added": [...] }` or `{ "removed": [...] }`.

An item carries at most one label of a group: adding a label that is in a group takes the item's other labels of that group off, and the same event lists them under `removed`.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Add `label_id` to the item's labels, and remove the item's other labels with the same `parent_label_id`, if it has one.
