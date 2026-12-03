# watchItem (version 1)

Watch an item to be notified about its comments and status changes.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `WatchItemArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |

## Permissions

Scopes: `items:read`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |

## Effects

Events: `item.watch_changed`.

Overrides the automatic watching rules in `specs/notifications.md`. The event is delivered only to the caller. Watching an item already watched explicitly is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the item's `watching` to true for the caller.
