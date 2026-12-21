# updateCriterion (version 1)

Change an acceptance criterion's text, or mark it met or not met.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateCriterionArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `criterion_id` | string (uuid) | yes | One of the item's criteria. |
| `fields` | object | yes | At least one of the fields below. |
| `fields.text` | string | no | The new text, 1 to 500 characters after normalisation. |
| `fields.met` | boolean | no | Whether the work meets the criterion. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `criterion.not_found` | The item has no criterion `criterion_id`. |

## Effects

Events: `item.updated`.

Setting the current values is applied without an event. The event records the change as `payload.changes.criteria: { "<criterion_id>": { "from": { "text": …, "met": … }, "to": { "text": …, "met": … } } }`.

## Concurrency

Conflicts if another actor changed the same criterion after `base.item_version`; `current` then holds the item's `criteria` and `version`. Changes to other criteria or fields do not conflict.

## Optimistic client effect

Set `text` and `met` of the criterion in `criteria` to the given fields.
