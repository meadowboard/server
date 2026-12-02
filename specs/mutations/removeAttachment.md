# removeAttachment (version 1)

Remove an attachment link from an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveAttachmentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `attachment_id` | string (uuid) | yes | The attachment. |

## Permissions

Scopes: `attachments:write`. The actor must also be allowed to see every item the args name; an item it may not see is reported as not found.

Actors with `items:propose` only, and agents or apps below the autonomy level for this mutation, get a proposal (`proposed`) instead.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `attachment.not_found` | The attachment does not exist or the actor cannot see its item. |

## Effects

Events: `attachment.removed`.

Removing an already removed attachment is applied without an event. Only the link is removed; the file itself is never touched.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the attachment locally.
