# linkItems (version 1)

Link two items.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `LinkItemsArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `from_item_id` | string (uuid) | yes | The item the link starts from. `base.item_version` refers to this item. |
| `to_item_id` | string (uuid) | yes | The item the link points to. |
| `kind` | `blocks` \| `relates` \| `duplicates` | yes | `blocks`: the from item blocks the to item. `duplicates`: the from item duplicates the to item. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | Either item does not exist or the actor cannot see it. |
| `link.self` | `from_item_id` equals `to_item_id`. |

## Effects

Events: `item.link_added`.

Items may be in different projects of the workspace. An existing link (or a missing one, for `unlinkItems`) is applied without an event. The event's subject is the from item; its payload holds `to_item_id` and `kind`. Actors who can see only one of the two items see the event only if they can see the subject.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Add the link `(from_item_id, to_item_id, kind)` locally.
