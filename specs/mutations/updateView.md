# updateView (version 1)

Change a saved view.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateViewArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `view_id` | string (uuid) | yes | The view. |
| `fields` | object | yes | Any of `name`, `description`, `shared`, `layout`, `filter`, `group_by`, `sub_group_by`, `order_by` and `properties`, as in `createView`. At least one. |

The scope and owner never change.

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. The owner changes a personal view; anyone who sees a shared view changes it, except guests, who are rejected with `permission.denied`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `view.not_found` | The view does not exist or the caller cannot see it. |
| `filter.invalid` | The filter is invalid. `detail` is the JSON pointer of the node at fault, under `/fields/filter`. |

## Effects

Events: `view.updated`, with only the fields that changed. A change to nothing is applied without an event. When the view is personal before and after, only its owner receives the event.

## Concurrency

Last writer wins per field.

## Optimistic client effect

Set the fields on the view.
