# createDocument (version 1)

Create a document in a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateDocumentArgs` in `specs/openapi/v1.yaml`.

A document is a long-form page that belongs to a project: a spec, a plan, a decision record or meeting notes. Anyone who can manage the project can create, edit and delete its documents. `GET /v1/projects/{projectId}/documents` lists them, most recently changed first, and `GET /v1/documents/{documentId}` reads one.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `document_id` | string (uuid) | yes | Id of the new document, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `title` | string | yes | 1–200 characters after trimming. |
| `body_md` | string | no | CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. Up to 200000 characters; empty by default. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |

## Effects

Events: `document.created`, carrying the whole document at version 1.

The actor is recorded as the document's creator and as the last to change it; `on_behalf_of` is recorded on the event from the request.

Documents are not part of the sync snapshot. Clients read them through the API and use `document.*` events on the stream as a hint to refresh.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: clients show the document once the server confirms it.
