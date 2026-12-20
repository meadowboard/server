# updateDocument (version 1)

Change a document's title or body.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateDocumentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `document_id` | string (uuid) | yes | The document. |
| `expected_version` | integer | no | The `version` of the document the change is based on. |
| `fields.title` | string | no | 1–200 characters after trimming. |
| `fields.body_md` | string | no | The whole new body. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. Up to 200000 characters. |

`fields` names at least one field. A field left out keeps its value.

## Permissions

The same as [`createDocument`](createDocument.md): scope `projects:write`, no guests, and membership of a `private` project unless the actor is an owner or admin. Risk: **low**, not proposable.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `document.not_found` | The document does not exist or the actor cannot see its project. |
| `project.archived` | The project is archived. |

## Effects

Events: `document.updated`, with the changed fields as `{from, to}` and the new `version`. The actor becomes the document's `updated_by_actor_id`. A change that leaves both fields as they were is applied without an event.

## Concurrency

With `expected_version`, the result is `conflict` when the document's version is not `expected_version`: someone changed it since the client read it. `current` carries the document's `title`, `body_md` and `version`, so the client can merge and send the change again. Without `expected_version` the last writer wins. Clients that edit the body should always send it, because the body is replaced as a whole.

## Optimistic client effect

None: documents are not synced. A client editing a document shows its own text until the server confirms or reports a conflict.
