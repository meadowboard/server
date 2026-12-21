# addCriterion (version 1)

Add an acceptance criterion to an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddCriterionArgs` in `specs/openapi/v1.yaml`.

Acceptance criteria are a checklist on an item that says when the work is done. Whoever does the work marks each criterion it meets (`updateCriterion`), and a reviewer checks them before accepting the item. They are useful in any project, and central to the `relay` method (`specs/data-model.md`).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `criterion_id` | string (uuid) | yes | The new criterion's id, chosen by the client. |
| `item_id` | string (uuid) | yes | The item. |
| `text` | string | yes | What must be true, 1 to 500 characters after normalisation. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `item.criteria_limit` | The item already has 50 criteria. |
| `mutation.id_conflict` | `criterion_id` is already in use. |

## Effects

Events: `item.updated`.

The criterion is added at the end of `criteria`, not met. The event records it as `payload.changes.criteria: { "<criterion_id>": { "from": null, "to": { "text": …, "met": false } } }`.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Append `{ "id": criterion_id, "text": text, "met": false }` to `criteria`.
