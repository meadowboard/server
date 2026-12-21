# removeCriterion (version 1)

Remove an acceptance criterion from an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveCriterionArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `criterion_id` | string (uuid) | yes | The criterion to remove. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |

## Effects

Events: `item.updated`.

Removing a criterion the item does not have is applied without an event. The event records the change as `payload.changes.criteria: { "<criterion_id>": { "from": { "text": …, "met": … }, "to": null } }`.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the criterion from `criteria`.
