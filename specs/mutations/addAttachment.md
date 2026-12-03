# addAttachment (version 1)

Attach a link to an external file to an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddAttachmentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `attachment_id` | string (uuid) | yes | Id of the new attachment, a client-generated UUIDv7. |
| `item_id` | string (uuid) | yes | The item. |
| `url` | string (uri) | yes | Where the file lives. The core stores the link only. (`https` only) |
| `name` | string | yes | (1–255 characters) |
| `mime_type` | string | no | (at most 255 characters) |
| `preview_url` | string (uri) | no | (`https` only) |

## Permissions

Scopes: `attachments:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |

## Effects

Events: `attachment.added`.

When the actor is an app, it is recorded as the attachment's source app.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Append the attachment.
