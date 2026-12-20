# removeProjectLink (version 1)

Remove a link from a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RemoveProjectLinkArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `link_id` | string (uuid) | yes | The link. |

## Permissions

The same as [`addProjectLink`](addProjectLink.md): scope `projects:write`, no guests, and membership of a `private` project unless the actor is an owner or admin. Risk: **low**, not proposable.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project_link.not_found` | The link does not exist or the actor cannot see its project. |
| `project.archived` | The project is archived. |

## Effects

Events: `project_link.removed`. Removing a link that was already removed is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None: clients drop the link once the server confirms it.
