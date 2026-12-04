# deleteView (version 1)

Delete a saved view.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteViewArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `view_id` | string (uuid) | yes | The view. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. The same callers as for `updateView`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level. MCP marks it destructive.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `view.not_found` | The view does not exist or the caller cannot see it. |

## Effects

Events: `view.deleted`. Favourites that point at the view stop working, and clients drop them.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the view.
