# unsnoozeNotifications (version 1)

Bring snoozed notifications of the caller back to the inbox now.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UnsnoozeNotificationsArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `notification_ids` | array of string (uuid) | yes | Notifications to bring back. Ids that are unknown, not the caller's or not snoozed are ignored. (1 to 500) |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|

## Effects

Events: `notification.unsnoozed`.

Clears `snoozed_until` on the matching notifications. They stay unread. One `notification.unsnoozed` event lists the ids that changed, delivered only to the caller. Nothing to change is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Clear `snoozed_until` on the matching local notifications.
