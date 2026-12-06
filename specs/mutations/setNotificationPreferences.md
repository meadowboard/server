# setNotificationPreferences (version 1)

Choose which notifications are also pushed to the caller's devices.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetNotificationPreferencesArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `push` | object | yes | Per reason, whether to push. Reasons not given keep their current setting. |
| `push.mentioned` | boolean | no |  |
| `push.assigned` | boolean | no |  |
| `push.review_requested` | boolean | no |  |
| `push.proposal_decided` | boolean | no |  |
| `push.commented` | boolean | no |  |
| `push.status_changed` | boolean | no |  |
| `push.change_set_waiting` | boolean | no |  |
| `push.change_set_decided` | boolean | no |  |

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|

## Effects

Events: `notification.preferences_changed`.

The event is delivered only to the caller. In-app notifications can't be turned off; only push can.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Update the local preferences.
