# snoozeNotifications (version 1)

Hide the caller's notifications until a time. When the time comes they are back in the inbox, unread.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SnoozeNotificationsArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `notification_ids` | array of string (uuid) | yes | Notifications to snooze. Ids that are unknown or not the caller's are ignored. (1 to 500) |
| `until` | string (date-time) | yes | When the notifications come back. Must be after the time the server applies the mutation and at most 90 days after it. |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `mutation.args_invalid` | `until` is not in the future, or more than 90 days ahead (detail `until`). |

## Effects

Events: `notification.snoozed`.

Sets `snoozed_until` and clears `read_at` on the matching notifications, so they come back unread. Snoozing a snoozed notification moves its time. One `notification.snoozed` event lists the ids that changed and the time, delivered only to the caller. Nothing to snooze is applied without an event.

While `snoozed_until` is in the future, `GET /v1/notifications` and the unread count leave the notification out. Afterwards it is shown again in its usual place, ordered by when it was created. Snoozing does not change `archived_at`. Marking everything read up to a time (`markNotificationsRead` with `up_to`) skips notifications that are still snoozed. Snoozed notifications are still deleted when the retention period ends.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`. The last snooze wins.

## Optimistic client effect

Set `snoozed_until` to `until` and clear `read_at` on the matching local notifications.
