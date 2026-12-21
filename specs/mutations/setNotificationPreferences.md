# setNotificationPreferences (version 1)

Choose which notifications are also pushed to the caller's devices or emailed to them, and pause pushes for a while.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetNotificationPreferencesArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `push` | object | no | Per reason, whether to push. Reasons not given keep their current setting. |
| `email` | object | no | Per reason, whether to email (`specs/notifications.md`, Email delivery). Reasons not given keep their current setting. |
| `push_paused_until` | date-time or null | no | Pause pushes until this time; `null` resumes them. Left out, the pause stays as it is. A time in the past means pushes are not paused. |
| `push_quiet_hours` | object or null | no | `{start, end, time_zone}`: a daily window, as `HH:MM` on the wall clock of an IANA time zone, in which nothing is pushed. `null` removes it. Left out, it stays as it is. |
| `push.mentioned` | boolean | no |  |
| `push.assigned` | boolean | no |  |
| `push.review_requested` | boolean | no |  |
| `push.proposal_decided` | boolean | no |  |
| `push.replied` | boolean | no |  |
| `push.commented` | boolean | no |  |
| `push.status_changed` | boolean | no |  |
| `push.due_soon` | boolean | no |  |
| `push.overdue` | boolean | no |  |
| `push.project_update_posted` | boolean | no |  |
| `push.change_set_waiting` | boolean | no |  |
| `push.change_set_decided` | boolean | no |  |
| `email.mentioned` | boolean | no |  |
| `email.assigned` | boolean | no |  |
| `email.review_requested` | boolean | no |  |
| `email.proposal_decided` | boolean | no |  |
| `email.replied` | boolean | no |  |
| `email.commented` | boolean | no |  |
| `email.status_changed` | boolean | no |  |
| `email.due_soon` | boolean | no |  |
| `email.overdue` | boolean | no |  |
| `email.project_update_posted` | boolean | no |  |
| `email.change_set_waiting` | boolean | no |  |
| `email.change_set_decided` | boolean | no |  |

At least one of `push`, `email`, `push_paused_until` and `push_quiet_hours` is given.

## Permissions

Scopes: none; only humans signed in with a session may use it. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans signed in with a session may use it, for themselves. Agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `notifications.quiet_hours_invalid` | `push_quiet_hours` names a time zone the server doesn't know, or its start and end are the same time. |

## Effects

Events: `notification.preferences_changed`.

The event carries the full push and email settings, `push_paused_until` and `push_quiet_hours` after the change. It is delivered only to the caller, and only when something changed. In-app notifications can't be turned off; only push and email can, per reason (and push all at once with a pause).

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Update the local preferences, including the email setting, the pause and the quiet hours.
