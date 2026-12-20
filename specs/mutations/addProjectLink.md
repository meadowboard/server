# addProjectLink (version 1)

Add a link to a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AddProjectLinkArgs` in `specs/openapi/v1.yaml`.

A project link points to a web page the project relies on: a design file, a dashboard, a chat channel or a repository. `GET /v1/projects/{projectId}/links` lists a project's links, oldest first. A project has at most 50.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `link_id` | string (uuid) | yes | Id of the new link, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `url` | string | yes | An absolute `https` URL with a host and without user info; anything else is rejected with `mutation.args_invalid`. |
| `title` | string | yes | 1–200 characters after trimming. |

## Permissions

Scopes: `projects:write`. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin`.

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `project.links_full` | The project already has 50 links. |

## Effects

Events: `project_link.added`, carrying the whole link.

Links are not edited: to change one, remove it with [`removeProjectLink`](removeProjectLink.md) and add it again. Project links are not part of the sync snapshot; clients read them through the API and use `project_link.*` events as a hint to refresh.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: clients show the link once the server confirms it.
