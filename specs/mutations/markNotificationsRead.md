# markNotificationsRead (version 1)

Mark the caller's notifications as read.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `MarkNotificationsReadArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `notification_ids` | array of string (uuid) | no | Notifications to mark. Ids that are unknown, not the caller's or already read are ignored. (at most 500) |
| `up_to` | string (date-time) | no | Mark every notification created at or before this time. Use instead of `notification_ids`. |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|

## Effects

Events: `notification.read`.

One `notification.read` event lists the ids that changed, delivered only to the caller. Nothing to mark is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set `read_at` on the matching local notifications.
