# createView (version 1)

Save a view.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateViewArgs` in `specs/openapi/v1.yaml`. Views are described in [`../views.md`](../views.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `view_id` | string (uuid) | yes | Id of the new view, a client-generated UUIDv7. |
| `scope` | object | yes | `{"kind": "workspace"}`, `{"kind": "team", "id": …}` or `{"kind": "project", "id": …}`. |
| `name` | string | yes | 1–100 characters. |
| `description` | string | no | What the view is for, in plain text. Surrounding whitespace is trimmed. (at most 500 characters, default empty) |
| `shared` | boolean | no | Default: false (personal). |
| `layout` | string | no | `list`, `board`, `table`, `timeline` or `calendar`. Default: `list`. |
| `filter` | ItemFilter | no | See [`../filters.md`](../filters.md). Default: `{"all": []}`. |
| `group_by`, `sub_group_by` | string \| null | no | One of `status`, `status_category`, `priority`, `assignee`, `label`, `cycle`, `release`, `project`, `team`, `parent`, or `field:<key>` for a custom field ([`specs/views.md`](../views.md#custom-fields)). `sub_group_by` needs `group_by` and differs from it. Default: none. |
| `order_by` | ItemOrder | no | Default: rank, ascending. |
| `properties` | string[] | no | At most 20, without repeats: item properties (`ViewProperty`) and `field:<key>` for custom fields. Default: `key`, `status`, `priority`, `assignee`. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests can create personal views only; a shared one is rejected with `permission.denied`. The view's owner is the caller's principal.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.not_found` | The scope's team does not exist or the caller cannot see it. |
| `project.not_found` | The scope's project does not exist or the caller cannot see it. |
| `filter.invalid` | The filter is invalid. `detail` is the JSON pointer of the node at fault, under `/filter`. |

## Effects

Events: `view.created`. For a personal view, only its owner receives it.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the view.
