# Events (draft)

Status: draft for maintainer review. This file defines the envelope and the catalogue. The schemas live in `specs/openapi/v1.yaml`, like the mutation args (see `docs/adr/0002-mutation-args-in-openapi.md`): `Event` is the envelope, `EventType` lists every type, and each type has a `<Type>Payload` schema (for example `ItemUpdatedPayload`). The `x-meadowboard-event-payloads` extension on `Event` maps each type to its payload schema.

## Envelope

```json
{
  "seq": 18234,
  "id": "0193c9e2-…",
  "type": "item.updated",
  "schema_version": 1,
  "workspace_id": "0193…",
  "occurred_at": "2026-12-02T17:50:00Z",
  "actor": { "id": "0193…", "kind": "agent" },
  "on_behalf_of": { "id": "0193…", "kind": "human" },
  "subject": { "kind": "item", "id": "0193…", "project_id": "0193…" },
  "mutation": { "name": "setStatus", "client_mutation_id": "0193…" },
  "payload": { "changes": { "status_id": { "from": "…", "to": "…" } }, "version": 42 }
}
```

Rules:
- `seq` is strictly increasing per workspace and is the only cursor. Consumers resume from their last `seq`. The only events that share a `seq` are the `access.revoked` events derived from one stored event (below), which are always delivered together.
- The events of one mutation have consecutive `seq`s: no other event comes between them. When a mutation also changes other subjects (for example the children of a moved or deleted item), their events come first and the event about the mutation's own subject comes last.
- `payload.changes` holds field-level before/after values (`{ "from": …, "to": … }`); a set such as `label_ids` records `{ "added": […], "removed": […] }` instead. That serves the audit timeline, three-way merge and client sync.
- `item.updated`, `item.confidentiality_changed`, `item.link_added` and `item.link_removed` carry `payload.version`, the item's version after the change, so clients can track the version they send as `base.item_version`. `item.created` carries the whole item, which has `version` 1. `item.access_granted` and `item.access_revoked` change who may see the item, not the item, so they leave its version alone and carry none.
- Likewise `project.updated`, `project.archived`, `project.unarchived`, `status.updated`, `label.updated`, `cycle.updated`, `release.updated`, `team.updated` and `view.updated` carry `payload.version`, the subject's version after the change, and the `*.created` events carry the whole object at version 1. A subject's `updated_at` is the `occurred_at` of the last event that changed it. A client following the events therefore holds the same values as a new snapshot.
- `on_behalf_of` is present only when the actor acted for someone else. An actor acting for itself (a human, or an app with its own client credentials token) has no `on_behalf_of`.
- `mutation` is present when the event came from a named client mutation, so a client can confirm its own optimistic change. The events an `approveProposal` applies have the proposer as `actor` (and its principal as `on_behalf_of`), because the change is theirs, and the approver's `approveProposal` as `mutation`, because that request made it happen. They confirm the approver's `approveProposal`, as its result does. Events about proposals (`proposal.*`) carry it too but never confirm it; the mutation's result does (see `specs/mutations-and-sync.md`, Confirm).
- `import_id` is present when an import wrote the event (`specs/export.md`). Imported data arrives as ordinary creation events.
- `automation_id` is present when an automation's run caused the event (`specs/automations.md`). The `actor` is then the workspace's automations agent and `on_behalf_of` the person who last saved the automation.
- The log is append-only, with recorded erasure. Corrections are new events. The one thing that can change in a stored event is that an owner or admin erases its text, or a person's name or email address in it (`specs/erasure.md`): the event then carries `erased_at`, its text fields are empty strings or `null`, and everything else in it is as it was.
- Visibility: an event is delivered only to recipients allowed to see its subject *at delivery time*. Losing access produces an `access.revoked` event for that recipient, and its client purges the subject.
- `access.revoked` is never written to the event log and no mutation declares it. When the server delivers an event after which a recipient can no longer see a subject it could see before, it gives that recipient an `access.revoked` for the subject instead, with the `id`, `seq`, `occurred_at`, `actor` and `on_behalf_of` of the event that caused it. The sync stream, the pull feed and webhooks derive it the same way, so a consumer that resumes from an older `seq` gets it too. One event can produce several, one per subject the recipient lost (for example a project and the items in it that the client holds), all with the same `seq`.
- Additive payload changes don't bump `schema_version`. Breaking changes do, and both versions are served during a deprecation window.

## Gaining access

An event that reveals a subject to a recipient who could not see it before carries nothing the recipient could build that subject from: `item.confidentiality_changed` holds only the changed fields. So the server tells the recipient explicitly:

- When it delivers a stored event after which a recipient may see a project or item it could not see before, it first gives that recipient an `access.granted` for the subject, with the `id`, `seq`, `occurred_at`, `actor` and `on_behalf_of` of that event, and then the event itself if the recipient may see it. It is never written to the log; the sync stream, the pull feed and webhooks derive it the same way.
- This happens when an item stops being confidential, its embargo ends, the recipient is granted access to it or becomes its assignee, the recipient joins a private project or the project becomes visible to them, or an item moves into a project they can see.
- On `access.granted` the client loads the subject through the API: for an item `GET /v1/items/{itemId}` (with its links) and `GET /v1/items/{itemId}/comments`, for a project a snapshot of that project (`GET /v1/sync/snapshot?scope=<project>`), and then continues the stream. Events for the subject at or below the snapshot's `seq` are ignored as usual.
- An embargo ends with time, not with a write, so the server writes an `item.embargo_ended` event when `embargo_until` passes. It is attributed to the actor (and `on_behalf_of`) who set the embargo and has no `mutation`.

## Retention

- Stored events are the audit log and are kept for the life of the workspace. Deleting an item leaves its earlier events in place in the log, but no API serves their content any more, except that `listDeletedContent` shows owners and admins the last title of an item or document so that they can choose what to erase (`specs/erasure.md`): `getItemTimeline` answers `404` for a deleted item, for every caller, `getActorActivity` leaves its events out, and the sync feed delivers only the `item.deleted` tombstone (to the recipients who could see the item when it was deleted). Nothing about a deleted item can then leak through a later change of roles or access lists. An owner or admin can erase the text of a deleted item, comment, document or project update from the stored events (`specs/erasure.md`); the feed then also delivers `item.erased`, `comment.erased`, `document.erased` or `project_update.erased`, so that apps delete their copies.
- The sync feed (`GET /v1/sync/events` and the sync stream) replays at most `MB_SYNC_REPLAY_DAYS` (default 30) of events. A cursor is too old when the first event after it occurred longer ago than that, so resuming would replay an event from before the window. It gets `410` on the feed or close code `4000` on the stream, and the client loads a new snapshot. A cursor with no event after it is never too old, so a client stays in sync with a workspace that has been quiet for longer than the window, and a snapshot's `seq` is always a valid cursor. Webhook deliveries are not replayed; apps catch up from the pull feed within the same window.
- The result of every mutation is kept for 90 days under its `client_mutation_id`, longer than the replay window, so a client that was offline for the whole window and resends its queue after loading a snapshot still gets the original results instead of applying anything twice.

## Pull feed

`GET /v1/sync/events?after=<seq>&limit=<n>` is the HTTP way to read the log, for sync clients without a socket, apps catching up after missed webhooks, and agents.

- It returns the events with `seq` greater than `after` that the caller may receive now, in `seq` order. Events the caller may not see are skipped without a trace. With `scope`, it returns only the events that matter for those projects, as on the sync stream (`specs/sync/stream.md`).
- `limit` defaults to 100, and is at least 1 and at most 1000. `after` is a `seq`, or `0` for the start of the log (too old once the workspace's first event is older than the replay window).
- `next_after` is the value to pass as `after` next. On a full page (`limit` events) it is the `seq` of the last event returned. Otherwise the caller has caught up, and `next_after` is the head of the log when the request was answered, which can be past the last returned event because of skipped events. A caller that has caught up polls again later with `next_after`.
- An `after` or `limit` that is not a valid number, or out of range, gets `400` with `problem.bad_request`. An `after` that is too old (see Retention) gets `410` with `problem.cursor_too_old`; the caller loads a new snapshot, or an app or agent starts again from the snapshot's `seq`.

## Catalogue

Consumers skip event types they do not know: new types are added in minor specs releases.

| Type | Subject | Payload | Notes |
|---|---|---|---|
| `project.created` | project | `ProjectCreatedPayload` | The project with its default statuses. |
| `project.updated` | project | `ProjectUpdatedPayload` |  |
| `project.archived` | project | `ProjectArchivedPayload` |  |
| `project.unarchived` | project | `ProjectUnarchivedPayload` |  |
| `project.member_added` | project | `ProjectMemberAddedPayload` |  |
| `project.member_removed` | project | `ProjectMemberRemovedPayload` |  |
| `status.created` | status | `StatusCreatedPayload` |  |
| `status.updated` | status | `StatusUpdatedPayload` |  |
| `status.deleted` | status | `StatusDeletedPayload` | Items were moved to the replacement by earlier item.updated events. |
| `label.created` | label | `LabelCreatedPayload` |  |
| `label.updated` | label | `LabelUpdatedPayload` |  |
| `label.deleted` | label | `LabelDeletedPayload` | Implies removal from every item. |
| `cycle.created` | cycle | `CycleCreatedPayload` |  |
| `cycle.updated` | cycle | `CycleUpdatedPayload` |  |
| `cycle.deleted` | cycle | `CycleDeletedPayload` | Implies clearing the cycle on every item. |
| `release.created` | release | `ReleaseCreatedPayload` |  |
| `release.updated` | release | `ReleaseUpdatedPayload` | Also shipping and reopening, as a change of `released_at`. |
| `release.deleted` | release | `ReleaseDeletedPayload` | Implies clearing the release on every item. |
| `project_update.posted` | project_update | `ProjectUpdatePostedPayload` | Carries the whole update. |
| `project_update.deleted` | project_update | `ProjectUpdateDeletedPayload` |  |
| `document.created` | document | `DocumentCreatedPayload` | Carries the whole document. |
| `document.updated` | document | `DocumentUpdatedPayload` |  |
| `document.deleted` | document | `DocumentDeletedPayload` |  |
| `project_link.added` | project_link | `ProjectLinkAddedPayload` | Carries the whole link. |
| `project_link.removed` | project_link | `ProjectLinkRemovedPayload` |  |
| `item_template.created` | item_template | `ItemTemplateCreatedPayload` | Carries the whole template. |
| `item_template.updated` | item_template | `ItemTemplateUpdatedPayload` |  |
| `item_template.deleted` | item_template | `ItemTemplateDeletedPayload` |  |
| `intake.created` | intake | `IntakeCreatedPayload` | Carries the whole intake. |
| `intake.updated` | intake | `IntakeUpdatedPayload` |  |
| `intake.deleted` | intake | `IntakeDeletedPayload` |  |
| `request.submitted` | request | `RequestSubmittedPayload` | Ids and the state only, never text (`specs/requests.md`). |
| `request.message_added` | request | `RequestMessageAddedPayload` | The message's id and direction. |
| `request.updated` | request | `RequestUpdatedPayload` |  |
| `request.note_added` | request | `RequestNoteAddedPayload` | The note's id only. |
| `request.item_linked` | request | `RequestItemLinkedPayload` |  |
| `request.item_unlinked` | request | `RequestItemUnlinkedPayload` |  |
| `held_submission.declined` | held_submission | `HeldSubmissionDeclinedPayload` | The intake's id, nothing the sender wrote. |
| `contact.blocked` | contact | `ContactBlockedPayload` |  |
| `contact.unblocked` | contact | `ContactUnblockedPayload` |  |
| `initiative.created` | initiative | `InitiativeCreatedPayload` | Carries the initiative, without projects. |
| `initiative.updated` | initiative | `InitiativeUpdatedPayload` |  |
| `initiative.deleted` | initiative | `InitiativeDeletedPayload` | Its projects are not changed. |
| `initiative.project_added` | initiative | `InitiativeProjectPayload` | The subject's `project_id` is the project, so only readers who can see it receive the event. |
| `initiative.project_removed` | initiative | `InitiativeProjectPayload` | As `initiative.project_added`. |
| `team.created` | team | `TeamCreatedPayload` | Carries the team with its first members. |
| `team.updated` | team | `TeamUpdatedPayload` |  |
| `team.deleted` | team | `TeamDeletedPayload` | Only teams without projects are deleted. |
| `team.member_added` | team | `TeamMemberAddedPayload` | The new member can see the team's projects. |
| `team.member_removed` | team | `TeamMemberRemovedPayload` | Viewers that lose access get `access.revoked`. |
| `view.created` | view | `ViewCreatedPayload` | A personal view's events reach only its owner (specs/views.md). |
| `view.updated` | view | `ViewUpdatedPayload` |  |
| `view.deleted` | view | `ViewDeletedPayload` |  |
| `item.created` | item | `ItemCreatedPayload` | Full snapshot. |
| `item.updated` | item | `ItemUpdatedPayload` | `changes` holds only the changed fields: `{from, to}` per field, `{added, removed}` for `label_ids`, , `custom_fields` nested by the app's manifest id and key, and `criteria` keyed by criterion id with `null` for a criterion that did not exist or was removed. |
| `item.deleted` | item | `ItemDeletedPayload` | Tombstone. Carries no content. |
| `item.confidentiality_changed` | item | `ItemConfidentialityChangedPayload` |  |
| `item.access_granted` | item | `ItemAccessGrantedPayload` | Visible to viewers with explicit access to the item. |
| `item.access_revoked` | item | `ItemAccessRevokedPayload` | Visible to viewers with explicit access to the item. |
| `item.link_added` | item | `ItemLinkAddedPayload` | The subject is the from item. |
| `item.link_removed` | item | `ItemLinkRemovedPayload` | The subject is the from item. |
| `comment.created` | comment | `CommentCreatedPayload` |  |
| `comment.edited` | comment | `CommentEditedPayload` |  |
| `comment.deleted` | comment | `CommentDeletedPayload` | Deleting a comment emits one for each of its replies first. |
| `comment.reaction_added` | comment | `CommentReactionPayload` | Carries the emoji and who reacted. Reacting again with the same emoji emits nothing. |
| `comment.reaction_removed` | comment | `CommentReactionPayload` | As `comment.reaction_added`. Deleting a comment removes its reactions without these events. |
| `comment.resolved` | comment | `CommentResolvedPayload` | A top-level comment's thread was resolved. Carries when and by whom. |
| `comment.unresolved` | comment | `CommentUnresolvedPayload` | The thread is open again. |
| `attachment.added` | attachment | `AttachmentAddedPayload` |  |
| `attachment.removed` | attachment | `AttachmentRemovedPayload` |  |
| `worklog.logged` | worklog | `WorklogLoggedPayload` | Carries the whole worklog. Seen by whoever can see the item. |
| `worklog.deleted` | worklog | `WorklogDeletedPayload` |  |
| `item.erased` | item | `ItemErasedPayload` | The text of a deleted item was erased from the log (`specs/erasure.md`). Delivered like the item's `item.deleted`. Whoever stored a copy deletes it. |
| `comment.erased` | comment | `CommentErasedPayload` | The text of a deleted comment was erased from the log. Whoever stored a copy deletes it. |
| `document.erased` | document | `DocumentErasedPayload` | The title and body of a deleted document were erased from the log. Whoever stored a copy deletes it. |
| `project_update.erased` | project_update | `ProjectUpdateErasedPayload` | The body of a deleted project update was erased from the log. Whoever stored a copy deletes it. |
| `project.erasure_hold_changed` | project | `ProjectErasureHoldChangedPayload` | An owner set or released the project's erasure hold (`specs/erasure.md`). Delivered only to owners and admins. |
| `actor.erased` | actor | `ActorErasedPayload` | A person's data was erased (`specs/erasure.md`). `actor` is the person's actor as it is now, with a placeholder name. Delivered to every member, guests included. Whoever stored the person's name or email address deletes it. |
| `timer.started` | actor | `TimerStartedPayload` | Delivered only to the person whose timer it is (`specs/time-tracking.md`). |
| `timer.stopped` | actor | `TimerStoppedPayload` | Delivered only to the person. `worklog_id` is null when the timer was discarded. |
| `proposal.created` | proposal | `ProposalCreatedPayload` |  |
| `proposal.approved` | proposal | `ProposalApprovedPayload` | Followed by the events of the applied mutation. |
| `proposal.rejected` | proposal | `ProposalRejectedPayload` |  |
| `proposal.reopened` | proposal | `ProposalReopenedPayload` | The person who rejected the proposal took the rejection back (`specs/mutations/reopenProposal.md`); it is `open` again. |
| `proposal.conflict` | proposal | `ProposalConflictPayload` |  |
| `proposal.superseded` | proposal | `ProposalSupersededPayload` | A newer proposal from the same proposer replaced it (`specs/mutations/createProposal.md`, Superseding) and this event follows that proposal's `proposal.created`, or the proposer was disabled, in which case `superseded_by_proposal_id` is null. |
| `actor.created` | actor | `ActorCreatedPayload` | `agent` is present for agents. |
| `actor.disabled` | actor | `ActorDisabledPayload` |  |
| `actor.enabled` | actor | `ActorEnabledPayload` |  |
| `agent.updated` | actor | `AgentUpdatedPayload` |  |
| `agent.paused` | actor | `AgentPausedPayload` |  |
| `agent.resumed` | actor | `AgentResumedPayload` |  |
| `agent.client_secret_created` | actor | `AgentClientSecretCreatedPayload` | Never contains the secret. Visible to the owner and admins only. |
| `member.added` | actor | `MemberAddedPayload` |  |
| `member.role_changed` | actor | `MemberRoleChangedPayload` |  |
| `member.removed` | actor | `MemberRemovedPayload` |  |
| `invitation.created` | invitation | `InvitationCreatedPayload` | Visible to owners and admins only, because it contains an email address. See `specs/members.md`. |
| `invitation.revoked` | invitation | `InvitationRevokedPayload` | Visible to owners and admins only. |
| `invitation.accepted` | invitation | `InvitationAcceptedPayload` | The actor is the person who accepted. Visible to owners and admins only. |
| `token.issued` | actor | `TokenIssuedPayload` | Never contains the token. Visible to admins only. |
| `token.revoked` | actor | `TokenRevokedPayload` | Visible to admins only. |
| `app.installed` | app | `AppInstalledPayload` |  |
| `app.updated` | app | `AppUpdatedPayload` | The installed manifest changed. See `specs/apps.md`. |
| `app.scopes_changed` | app | `AppScopesChangedPayload` |  |
| `app.uninstalled` | app | `AppUninstalledPayload` |  |
| `app.webhook_secret_rotated` | app | `AppWebhookSecretRotatedPayload` | Never contains a secret. |
| `app.webhook_disabled` | app | `AppWebhookDisabledPayload` |  |
| `app.webhook_enabled` | app | `AppWebhookEnabledPayload` |  |
| `access.revoked` | any | `AccessRevokedPayload` | Per recipient, derived at delivery and never stored (see the rules above). The recipient deletes the subject and everything under it from local state. |
| `export.created` | export | `ExportCreatedPayload` | Visible to the exporting actor, owners and admins only. See `specs/export.md`. |
| `export.ready` | export | `ExportReadyPayload` | Visible to the exporting actor, owners and admins only. |
| `field.created` | field | `FieldCreatedPayload` | Events of a project's field carry its project; those of a workspace-wide field reach every signed-in viewer with `projects:read` or `items:read`. See `specs/fields.md`. |
| `field.updated` | field | `FieldUpdatedPayload` |  |
| `field.archived` | field | `FieldArchivedPayload` |  |
| `field.unarchived` | field | `FieldArchivedPayload` |  |
| `automation.created` | automation | `AutomationCreatedPayload` | Delivered as `field.*`: a project's automation follows the project, a workspace-wide one reaches every signed-in viewer with `projects:read` or `items:read`. See `specs/automations.md`. |
| `automation.updated` | automation | `AutomationUpdatedPayload` |  |
| `automation.deleted` | automation | `AutomationDeletedPayload` |  |
| `automation.failed` | automation | `AutomationFailedPayload` | Written by the server when a run fails, without a `mutation`. Delivered like the automation's other events. See `specs/automations.md`, Failures. |
| `settings.updated` | settings | `SettingsUpdatedPayload` | The subject id is the workspace id. Visible to every signed-in viewer with `projects:read` or `items:read`. See `specs/config.md`, Settings. |
| `change_set.created` | change_set | `ChangeSetCreatedPayload` | Visible to the author, owners and admins only, with `config:propose` or `projects:write`. See `specs/change-sets.md`. |
| `change_set.updated` | change_set | `ChangeSetUpdatedPayload` | The whole change set after the change. Visible like `change_set.created`. |
| `change_set.discarded` | change_set | `ChangeSetDiscardedPayload` | Visible like `change_set.created`. |
| `change_set.applied` | change_set | `ChangeSetAppliedPayload` | After the events of every step, which name the `applyChangeSet` mutation. Visible like `change_set.created`. |
| `import.completed` | import | `ImportCompletedPayload` | After every creation event of the import. Visible to owners and admins only. |
| `model_provider.updated` | model_provider | `ModelProviderUpdatedPayload` | Never contains the API key. Visible to owners and admins only. See `specs/model-providers.md`. |
| `model_provider.removed` | model_provider | `ModelProviderRemovedPayload` | Visible to owners and admins only. |
| `item.watch_changed` | item | `ItemWatchChangedPayload` | Delivered only to the person whose watch state changed. See `specs/notifications.md`. |
| `project.follow_changed` | project | `ProjectFollowChangedPayload` | Delivered only to the person who chose to follow the project or not. See `specs/notifications.md`. |
| `notification.created` | notification | `NotificationCreatedPayload` | Delivered only to the recipient. Never sent to apps or webhooks. |
| `notification.read` | notification | `NotificationReadPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.unread` | notification | `NotificationUnreadPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.archived` | notification | `NotificationArchivedPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.unarchived` | notification | `NotificationUnarchivedPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.snoozed` | notification | `NotificationSnoozedPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.unsnoozed` | notification | `NotificationUnsnoozedPayload` | Delivered only to the recipient. The subject is the first notification in the list. |
| `notification.preferences_changed` | actor | `NotificationPreferencesChangedPayload` | Delivered only to the person. |
| `favorites.changed` | actor | `FavoritesChangedPayload` | The whole list. Delivered only to the person. |
| `preferences.changed` | actor | `PreferencesChangedPayload` | Every key after the change. Delivered only to the person. |
| `access.granted` | project, item | `AccessGrantedPayload` | Per recipient, derived at delivery and never stored (see Gaining access). The recipient loads the subject through the API. |
| `item.embargo_ended` | item | `ItemEmbargoEndedPayload` | Written by the server when `embargo_until` passes. No `mutation`; attributed to the actor who set the embargo. |
| `item.due_soon` | item | `ItemDueSoonPayload` | Written by the server on the day before an open item's due day. No `mutation`; attributed to the actor who last set `due_on`. See `specs/notifications.md`, Due dates. |
| `item.overdue` | item | `ItemOverduePayload` | Written by the server on the day after an open item's due day. No `mutation`; attributed to the actor who last set `due_on`. See `specs/notifications.md`, Due dates. |
| presence | item | not stored | Not an event: `presence` frames on the sync socket (`specs/sync/stream.md`), never stored in `events` or delivered by webhook. |
