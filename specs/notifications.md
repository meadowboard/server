# Notifications (draft)

Status: draft for maintainer review. Notifications tell a person that something they care about happened. They are created by the server from events, kept in a per-person inbox, synced to that person's clients, and optionally pushed to their devices. Only humans get notifications. Agents and apps follow the event stream and webhooks instead.

## When a notification is created

When the server stores an event, it works out the recipients for each rule below and creates at most one notification per recipient and event, with the first matching `reason`:

| `reason` | Event | Recipients |
|---|---|---|
| `mentioned` | `comment.created`, `comment.edited` (newly added mentions only), `item.created`, `item.updated` of `body_md` (newly added mentions only) | Humans mentioned in the text |
| `assigned` | `item.created` or `item.updated` that sets `assignee_actor_id` | The new assignee |
| `review_requested` | `proposal.created` | The proposer's principal (the human who owns the agent or app), and owners and admins when the principal is not a human |
| `proposal_decided` | `proposal.approved`, `proposal.rejected`, `proposal.conflict` | The proposer's principal |
| `replied` | `comment.created` of a reply (`parent_comment_id` set) | The authors of the comment replied to and of its earlier replies |
| `commented` | `comment.created` | Watchers of the item |
| `status_changed` | `item.updated` of `status_id` | Watchers of the item |
| `due_soon` | `item.due_soon` | The item's assignee (see Due dates) |
| `overdue` | `item.overdue` | The item's assignee (see Due dates) |
| `project_update_posted` | `project_update.posted` | The project's followers (see Following projects) |
| `change_set_waiting` | `change_set.created`, when the request acts with a role other than `owner` or `admin` | Every active human owner and admin |
| `change_set_decided` | `change_set.applied`, `change_set.discarded` | The person the change set was drafted for (its author when a person drafted it), when that is a human |

`change_set.updated` creates no notification. A change set drafted by or for an owner or admin (including one made by `revertChangeSet`, and one the setup assistant drafts for the admin talking to it) waits for no one, so it creates no `change_set_waiting`. Project update notifications have no item either: clients link them through `event.subject` (`{kind: "project_update", id}`) and `event.payload.update.project_id`. Change set notifications have no item: `item_id` is `null`, and clients link them through `event.subject` (`{kind: "change_set", id}`), taking the title from `event.payload.change_set.title` or, for applied and discarded, `event.payload.title`.

A person is never notified about a change they made themselves, or one made on their behalf by their own agent or app (`actor` or `on_behalf_of` is the recipient). The exceptions are `review_requested`, because a person is asked to review what their own agent or app proposes, and `due_soon` and `overdue`, which are reminders rather than changes. A notification is created only when the recipient may see the event's subject at that moment (`specs/permissions.md`). It is shown only while they still may, and it disappears from the inbox when they lose access.

## Watching

A person watches an item when they created it, are or were its assignee, commented on it, or were mentioned in it, unless they explicitly unwatched it. `watchItem` and `unwatchItem` set the choice explicitly. An explicit choice wins over the automatic rules. `Item` doesn't carry watchers. A person's own watch state is in `ItemDetail.watching`.

## Following projects

A person follows a project when they lead it or are one of its members, unless they explicitly unfollowed it. Anyone who can see a project can follow it with `followProject`, and stop with `unfollowProject`; an explicit choice wins over the automatic rule. Followers are told about the project's updates. `ProjectDetail.following` holds the caller's own state.

## Due dates

The server reminds people about due days. An item is open while its status's category is neither `done` nor `cancelled`, and neither it nor its project is archived. Days are read in the workspace's time zone (`workspace_settings.timezone`, `specs/data-model.md`), because `due_on` is a calendar day without a time zone.

- From 09:00 on the day before an open item's `due_on`, the server writes `item.due_soon` for it.
- From 09:00 on the day after an open item's `due_on`, the server writes `item.overdue` for it.

Each is written at most once per item and due day: moving `due_on` to another day makes the item due for its own reminders again, and moving it back does not repeat one already written. A due day set on that day or later (for example `due_on` set to today) gets no `item.due_soon`, because the person setting it already knows. A reminder whose whole day passed without the server running (from 09:00 to midnight) is skipped, never sent late.

Both events are about the item and are delivered like its other events (`specs/events.md`). They change nothing, so the item's `version` stays the same. They have no `mutation`, and are attributed to the actor who last set the item's `due_on`, with the same `on_behalf_of`; when that is not known, to the item's creator.

They notify the item's assignee when that is a human, and the owner of the agent when an agent is assigned. An item assigned to an app, or to no one, notifies its watchers instead.

## Mentions

A mention in Markdown (an item body or a comment) is a link whose target is `mention:` followed by the actor id, for example `[@Jana Nováková](mention:0193a5e0-…)`. Clients insert mentions with an actor picker and render them as mention chips. Other renderers show the link text. The server ignores the link text and resolves the actor by id, and a mention of an actor that doesn't exist or can't see the item notifies no one. Mentions of agents and apps are allowed for display but never create notifications.

## Inbox

`GET /v1/notifications` lists the caller's notifications, newest first, with `unread` and `cursor`/`limit` filters. Each `Notification` holds the `reason`, the `event` that caused it (as the caller may see it), and `read_at`. `GET /v1/notifications/unread-count` returns the badge number.

Reading state changes through mutations, so it syncs across a person's devices:

- `markNotificationsRead` marks notifications as read, by ids or everything up to a time. `markNotificationsUnread` marks them unread again.
- `archiveNotifications` takes notifications out of the inbox: `GET /v1/notifications` and the unread count leave archived ones out. `unarchiveNotifications` brings them back. Archived notifications are still deleted when the retention period ends.
- `snoozeNotifications` hides notifications until a time, then they are back in the inbox, unread. The list and the unread count leave them out until then. `unsnoozeNotifications` brings them back early.
- `setNotificationPreferences` chooses, per reason, whether a notification is also pushed and whether it is also emailed. `GET /v1/notifications/preferences` returns the current choice for every reason.

Notifications and their read state reach the person's own clients on the sync stream as `notification.created`, `notification.read`, `notification.unread`, `notification.archived`, `notification.unarchived`, `notification.snoozed` and `notification.unsnoozed` events. These events are delivered only to the recipient, never to anyone else, never to apps and never by webhook.

## Push delivery

Push goes through a delivery abstraction with one channel per platform. v0 has `web_push` (RFC 8030 with VAPID, RFC 8292, and payload encryption, RFC 8291). `apns` and `fcm` are added for native apps later, with no API change.

- `GET /v1/push/vapid-public-key` returns the deployment's VAPID public key, for `PushManager.subscribe`. A deployment without `MB_VAPID_PRIVATE_KEY` (`specs/operations.md`) answers `404` with `push.not_configured`, here and on `POST /v1/push-subscriptions`.
- `POST /v1/push-subscriptions` registers a device, using the browser's `PushSubscription` JSON. `GET /v1/push-subscriptions` lists the person's devices, and `DELETE /v1/push-subscriptions/{id}` removes one (`404 push.subscription_not_found` for an id that is not one of theirs). A subscription belongs to the signed-in person and needs a session; other credentials get `403 permission.denied`. The server deletes a subscription when the push service answers `404` or `410`.
- Registering an endpoint that is already registered replaces its keys and label and keeps its id, and moves it to the signed-in person if someone else had registered it, because a browser profile has one endpoint whoever is signed in. Keys that are not a P-256 public key (`p256dh`, 65 bytes uncompressed) and a 16-byte `auth` secret, both base64url, are rejected with `422 push.subscription_invalid`.
- A push is sent for a new notification when the person's preferences allow it for that reason. Defaults: push on for `mentioned`, `assigned`, `review_requested`, `replied`, `due_soon`, `overdue`, `change_set_waiting` and `change_set_decided`, and off for the rest.
- A person can pause all pushes until a time (`push_paused_until`, set with `setNotificationPreferences`). A notification created while pushes are paused is not pushed, then or later; it still reaches the inbox and the unread count. The pause ends by itself at that time.
- A person can also set quiet hours (`push_quiet_hours`): a daily window, such as 22:00 to 07:00 in `Europe/Prague`, read on that time zone's wall clock, so it follows daylight saving time. A notification created inside the window is not pushed, then or later; it still reaches the inbox. A window whose end is not after its start runs over midnight.
- The push payload is encrypted end to end, and holds the notification id, the item reference and a title and body localised in the person's locale. For an item that is confidential or under embargo, the payload holds only the notification id and the generic text "You have a new notification", because device lock screens are not private. The client fetches the details after the person opens it.
- Pushes are collapsed per item with the `Topic` header, so a burst of changes shows as one notification on the device.
- The payload is a JSON object:

  ```json
  {
    "notification_id": "0193…",
    "workspace_id": "0193…",
    "reason": "mentioned",
    "item": { "id": "0193…", "ref": "WEB-12", "title": "Fix the export button" },
    "title": "WEB-12 Fix the export button",
    "body": "You were mentioned"
  }
  ```

  For a confidential or embargoed item (or one that was deleted), only `notification_id`, `workspace_id` and `title` (the generic text) are present. `title` and `body` are ready to show; `reason` and `item` let the client build its own text.

  A change set notification carries `change_set` instead of `item`, and its title is the change set's current title (change sets are never confidential; the generic text is used only if it can't be read). Its pushes are collapsed per change set:

  ```json
  {
    "notification_id": "0193…",
    "workspace_id": "0193…",
    "reason": "change_set_waiting",
    "change_set": { "id": "0193…", "title": "Set up the Support team" },
    "title": "Set up the Support team",
    "body": "Waiting for your review"
  }
  ```
  A project update notification carries `project` instead of `item`, and its title is the project's name. Its pushes are collapsed per project:

  ```json
  {
    "notification_id": "0193…",
    "workspace_id": "0193…",
    "reason": "project_update_posted",
    "project": { "id": "0193…", "name": "Mobile app" },
    "title": "Mobile app",
    "body": "New project update"
  }
  ```
- A due-date notification's push (`due_soon`, `overdue`) is built like any other item's, with the body "Due tomorrow" or "Overdue".
- Delivery goes through the outbox: the `notification.created` event gets one outbox row per device, written in the same transaction. A worker sends them, and checks again just before sending that the person may still see the notification, so access revoked in the meantime means no push. `mentioned`, `assigned`, `review_requested`, `replied` and `change_set_waiting` are sent with `Urgency: high`, the rest with `normal`, and with a `TTL` of 24 hours.
- A failed attempt (a network error, `408`, `429` or `5xx`) is retried after 30 seconds, doubling up to an hour, for at most 8 attempts. Other `4xx` answers are not retried. Push services are only contacted on public addresses: an endpoint that resolves to a loopback, private or link-local address is never called, and redirects are not followed.

## Email delivery

A person who doesn't open Meadowboard for a while still hears about what needs them, by email. Email is sent only when the deployment has a mail server (`MB_SMTP_URL`) and a public URL for the workspace (`MB_BASE_DOMAIN` or `MB_PUBLIC_URL`, `specs/operations.md`), because every email links back to the client.

- A notification is emailed when, 10 minutes after it was created, it is still unread, not archived and not snoozed, the person's preferences allow email for its reason, the person is an active human member, and they may still see the event (`specs/permissions.md`). Reading it on any device within those 10 minutes means no email.
- Defaults: email on for `mentioned`, `assigned`, `review_requested`, `replied`, `overdue` and `change_set_waiting`, and off for the rest. The push pause and quiet hours don't apply to email.
- Each notification is considered for email once. One that is not emailed then (read, archived, snoozed, turned off or no longer visible) is never emailed later. One the server could not consider within 24 hours of its creation (for example because mail was not configured yet) is never emailed.
- The notifications that become due for one person in one workspace at the same time go out together, as one email. It lists at most 20, oldest first, and says how many more are in the inbox.
- The email goes to the person's account email address, in their locale. Each line holds the item's reference and title (or the change set's title, or the project's name) and the reason, with a link to the item (`/projects/{key}/items/{id}`) or, for anything else, to the inbox (`/inbox`). An item that is confidential or under embargo, or that was deleted, is listed only with the generic text "You have a new notification" and a link to the inbox, because email is not a private channel. The email ends with links to the inbox and to the notification preferences (`/preferences`).
- A failed send is tried again on the next pass, until 24 hours after the notification was created. An email is never sent twice for the same notification.

## Rules

- Notification text is never stored. Clients and push build it from the reason, the event and the message catalogue at display time, so it follows the reader's locale.
- Notifications are kept for 90 days, read or not.
- Every rule here is tested with a confidential item, proving that a person without access gets no notification, no push, no email and no event.
