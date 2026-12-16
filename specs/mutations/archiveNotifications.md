# archiveNotifications (version 1)

Archive the caller's notifications: they leave the inbox and its unread count, and stay until the retention period ends, so they can be restored.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ArchiveNotificationsArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `notification_ids` | array of string (uuid) | yes | Notifications to archive. Ids that are unknown, not the caller's or already archived are ignored. (1 to 500) |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|

## Effects

Events: `notification.archived`.

One `notification.archived` event lists the ids that changed and when, delivered only to the caller. Nothing to archive is applied without an event. Archiving does not change `read_at`.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set `archived_at` on the matching local notifications, to the time the mutation was issued.
