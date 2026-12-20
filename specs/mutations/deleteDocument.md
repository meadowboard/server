# deleteDocument (version 1)

Delete a document.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteDocumentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `document_id` | string (uuid) | yes | The document. |

## Permissions

The same as [`createDocument`](createDocument.md): scope `projects:write`, no guests, and membership of a `private` project unless the actor is an owner or admin. Risk: **low**, not proposable.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `document.not_found` | The document does not exist or the actor cannot see its project. |
| `project.archived` | The project is archived. |

## Effects

Events: `document.deleted`. The audit log keeps the document's history.

Deleting a document that was already deleted is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None: documents are not synced. Clients remove the document from what they show once the server confirms.
