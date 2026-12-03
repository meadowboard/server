# setConfidential (version 1)

Make an item confidential or embargoed, or lift it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetConfidentialArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `confidential` | boolean | yes |  |
| `embargo_until` | string \| null (date-time) | yes | Hide the item until this time, or null for no embargo. |

## Permissions

Scopes: `items:write`, `confidential:read`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **high**. Agents apply it directly at autonomy level `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `item.confidential_not_allowed` | The caller is not an owner or admin and has no explicit access to the item (see `specs/permissions.md`). |

## Effects

Events: `item.confidentiality_changed`, then `item.updated` when the assignee is cleared.

When the item becomes restricted and its assignee could not see it any more (an agent or app without `confidential:read`), the server clears the assignee and records it in a separate `item.updated` event. An item may only be assigned to someone who can see it (see `assign`).

Recipients that lose access get an `access.revoked` derived at delivery (`specs/events.md`) and purge the item; it is not one of this mutation's events. Recipients that gain access get an `access.granted` derived at delivery and load the item through the API (`specs/events.md`, Gaining access). When an embargo passes, the server writes `item.embargo_ended`.

## Concurrency

Conflicts if `confidential` or `embargo_until` changed after `base.item_version`.

## Optimistic client effect

Set `confidential` and `embargo_until`. The item stays in the local store: the actor has `confidential:read`.
