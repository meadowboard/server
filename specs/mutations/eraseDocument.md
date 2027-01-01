# eraseDocument (version 1)

Erase the text of a deleted document from the event log.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `EraseDocumentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `document_id` | string (uuid) | yes | The deleted document. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners and admins. Anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `document.not_found` | The document never existed. |
| `document.not_deleted` | The document still exists. Delete it first with [`deleteDocument`](deleteDocument.md). |
| `erasure.held` | The document's project has an [erasure hold](setErasureHold.md). |

## Effects

Events: `document.erased`.

Erases what [`../erasure.md`](../erasure.md) lists: the title and body in every version of the document in the event log, the current values that stored results of conflicting [`updateDocument`](updateDocument.md) mutations carry, and the workspace's export files. This can't be undone. Erasing again is applied without an event. An archived project doesn't prevent it.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. The document is already gone from what clients show.
