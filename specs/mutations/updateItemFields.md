# updateItemFields (version 1)

Change the title, body, priority, cycle, release, parent, dates or estimate of an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateItemFieldsArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `fields` | object | yes | Only the fields to change. `null` clears a nullable field. |
| `fields.title` | string | no | Plain text. Leading and trailing whitespace is trimmed; the result must not be empty. (1–500 characters) |
| `fields.body_md` | string | no | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (at most 100000 characters) |
| `fields.priority` | integer | no | 0 none, 1 urgent, 2 high, 3 medium, 4 low. (0–4) |
| `fields.cycle_id` | string \| null (uuid) | no | Cycle of the item's project, or null to clear. |
| `fields.release_id` | string \| null (uuid) | no | Release of the item's project, or null to clear. |
| `fields.parent_item_id` | string \| null (uuid) | no | Parent in the same project, or null to clear. |
| `fields.start_on` | string \| null (date) | no | Planned start day, or null to clear. |
| `fields.due_on` | string \| null (date) | no | Due day, or null to clear. Must not be before the item's start day after the change. On a recurring item, a new due day moves the recurrence's `anchor_on` to it, and clearing it clears the recurrence (see [setItemRecurrence](setItemRecurrence.md)). |
| `fields.estimate` | integer \| null | no | Estimated size in the project's own units, or null to clear. (0–1000) Must be a value of the project's estimate scale. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `cycle.not_in_project` | `cycle_id` does not exist or belongs to another project. |
| `release.not_in_project` | `release_id` does not exist or belongs to another project. |
| `item.parent_not_found` | The parent does not exist, is in another project, or is not visible. |
| `item.parent_cycle` | The new parent is the item itself or one of its descendants. |
| `item.due_before_start` | After the change, the item's due day would be before its start day. Setting only one of them is checked against the item's current value of the other. |
| `item.estimate_not_in_scale` | The estimate is not a value of the project's estimate scale (`specs/data-model.md`, Rules). |

## Effects

Events: `item.updated`.

## Concurrency

Per field: a conflict is returned only if one of the given fields changed after `base.item_version`. Changes to other fields do not conflict.

## Optimistic client effect

Set each given field on the local item.
