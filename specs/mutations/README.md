# Mutations (draft)

Status: draft for maintainer review. Every write in Meadowboard is a named, versioned mutation submitted through `POST /v1/mutations` or the sync socket. `specs/mutations-and-sync.md` describes how the server handles them and how clients sync. This directory defines each mutation.

## Where the schemas live

The args of every mutation are a JSON Schema in `specs/openapi/v1.yaml` (OpenAPI 3.1, so the dialect is JSON Schema 2020-12):

| Component | Contents |
|---|---|
| `Mutation` | A `oneOf` over every mutation, discriminated by `name`. This is the request body of `submitMutation`. |
| `<Name>Mutation` | One mutation: `MutationEnvelope` plus a fixed `name`, the supported `version`s and its `args`. Carries `x-meadowboard-mutation` with its `scopes`, `events`, `risk`, whether it is `commutative` (`false` for mutations that create), whether it is `proposable`, the actor kinds that may submit it (`actors`), the mutation-specific rejections it can return with their HTTP status (`reasons`), and which workspace configuration it changes (`config`, see [Configuration](#configuration)). All eight are always present. A mutation that creates an entity also carries `creates`, the name of the arg that holds the new entity's id, such as `item_id` for `createItem`. |
| `<Name>Args` | The args of one mutation, e.g. `SetStatusArgs`. Unknown fields are rejected. |
| `MutationEnvelope`, `MutationBase`, `Evidence`, `MutationName` | The shared envelope fields. |

Each mutation also has a page here (`<name>.md`) with its permissions, validation, effects, concurrency behaviour and optimistic client effect. The schema is authoritative for the shape of the args; the page is authoritative for behaviour. See `docs/adr/0002-mutation-args-in-openapi.md` for why the schemas live in the OpenAPI document.

`GET /v1/mutations` (`listMutations`) returns the policy part of every mutation's `x-meadowboard-mutation` (`name`, `versions`, `scopes`, `actors`, `risk`, `proposable` and `config`) as `MutationPolicy`, sorted by name, to any signed-in caller. It is the same for every workspace on a server version.

## Catalogue

| Mutation | Scopes | Events | Commutative |
|---|---|---|---|
| [`createItem`](createItem.md) | `items:write` | `item.created` | (creates) |
| [`updateItemFields`](updateItemFields.md) | `items:write` | `item.updated` | no, per field |
| [`setStatus`](setStatus.md) | `items:write` | `item.updated` | no |
| [`assign`](assign.md) | `items:write` | `item.updated` | no |
| [`addLabel`](addLabel.md) / [`removeLabel`](removeLabel.md) | `items:write` | `item.updated` | yes |
| [`setCustomFieldValue`](setCustomFieldValue.md) | `items:write` | `item.updated` | no, per field |
| [`linkItems`](linkItems.md) / [`unlinkItems`](unlinkItems.md) | `items:write` | `item.link_added` / `item.link_removed` | yes |
| [`moveItem`](moveItem.md) | `items:write` | `item.updated` | no |
| [`deleteItem`](deleteItem.md) | `items:write` | `item.deleted`, `item.updated` | no |
| [`archiveItem`](archiveItem.md) / [`unarchiveItem`](unarchiveItem.md) | `items:write` | `item.updated` | yes |
| [`addComment`](addComment.md) | `comments:write` | `comment.created` | yes |
| [`editComment`](editComment.md) | `comments:write` | `comment.edited` | last writer wins |
| [`deleteComment`](deleteComment.md) | `comments:write` | `comment.deleted` (also for each reply) | yes |
| [`addReaction`](addReaction.md) / [`removeReaction`](removeReaction.md) | `comments:write` | `comment.reaction_added` / `comment.reaction_removed` | yes |
| [`resolveComment`](resolveComment.md) / [`unresolveComment`](unresolveComment.md) | `comments:write` | `comment.resolved` / `comment.unresolved` | yes |
| [`addAttachment`](addAttachment.md) / [`removeAttachment`](removeAttachment.md) | `attachments:write` | `attachment.added` / `attachment.removed` | yes |
| [`setConfidential`](setConfidential.md) | `items:write`, `confidential:read` | `item.confidentiality_changed` | no |
| [`grantItemAccess`](grantItemAccess.md) / [`revokeItemAccess`](revokeItemAccess.md) | `items:write`, `confidential:read` | `item.access_granted` / `item.access_revoked` | yes |
| [`createProject`](createProject.md) | `projects:write` | `project.created` | (creates) |
| [`updateProject`](updateProject.md) | `projects:write` | `project.updated`, `project.member_added` | last writer wins |
| [`archiveProject`](archiveProject.md) / [`unarchiveProject`](unarchiveProject.md) | `projects:write` | `project.archived` / `project.unarchived` | yes |
| [`addProjectMember`](addProjectMember.md) / [`removeProjectMember`](removeProjectMember.md) | `projects:write` | `project.member_added` / `project.member_removed` | yes |
| [`createTeam`](createTeam.md) | `projects:write` | `team.created` | (creates) |
| [`updateTeam`](updateTeam.md) | `projects:write` | `team.updated` | last writer wins |
| [`deleteTeam`](deleteTeam.md) | `projects:write` | `team.deleted` | yes |
| [`addTeamMember`](addTeamMember.md) / [`removeTeamMember`](removeTeamMember.md) | `projects:write` | `team.member_added` / `team.member_removed` | yes |
| [`createInitiative`](createInitiative.md) | `projects:write`; not guests | `initiative.created` | (creates) |
| [`updateInitiative`](updateInitiative.md) | `projects:write`; not guests | `initiative.updated` | last writer wins |
| [`deleteInitiative`](deleteInitiative.md) | `projects:write`; not guests | `initiative.deleted` | yes |
| [`addInitiativeProject`](addInitiativeProject.md) / [`removeInitiativeProject`](removeInitiativeProject.md) | `projects:write`; not guests | `initiative.project_added` / `initiative.project_removed` | yes |
| [`createView`](createView.md) | `projects:write` | `view.created` | (creates) |
| [`updateView`](updateView.md) | `projects:write` | `view.updated` | last writer wins |
| [`deleteView`](deleteView.md) | `projects:write` | `view.deleted` | yes |
| [`createStatus`](createStatus.md) | `projects:write` | `status.created`, `status.updated` | (creates) |
| [`updateStatus`](updateStatus.md) | `projects:write` | `status.updated` | last writer wins |
| [`deleteStatus`](deleteStatus.md) | `projects:write` | `item.updated`, `status.deleted` | last writer wins |
| [`createLabel`](createLabel.md) | `projects:write` | `label.created` | (creates) |
| [`updateLabel`](updateLabel.md) | `projects:write` | `label.updated` | last writer wins |
| [`deleteLabel`](deleteLabel.md) | `projects:write` | `label.deleted` | yes |
| [`createCycle`](createCycle.md) | `projects:write` | `cycle.created` | (creates) |
| [`updateCycle`](updateCycle.md) | `projects:write` | `cycle.updated` | last writer wins |
| [`deleteCycle`](deleteCycle.md) | `projects:write` | `cycle.deleted` | yes |
| [`createRelease`](createRelease.md) | `projects:write` | `release.created` | (creates) |
| [`updateRelease`](updateRelease.md) | `projects:write` | `release.updated` | last writer wins |
| [`shipRelease`](shipRelease.md) / [`reopenRelease`](reopenRelease.md) | `projects:write` | `release.updated`, `item.updated` / `release.updated` | last writer wins |
| [`deleteRelease`](deleteRelease.md) | `projects:write` | `release.deleted` | yes |
| [`postProjectUpdate`](postProjectUpdate.md) | `projects:write` | `project_update.posted` | (creates) |
| [`deleteProjectUpdate`](deleteProjectUpdate.md) | `projects:write` | `project_update.deleted` | yes |
| [`createDocument`](createDocument.md) | `projects:write` | `document.created` | (creates) |
| [`updateDocument`](updateDocument.md) | `projects:write` | `document.updated` | conflicts on `expected_version`, else last writer wins |
| [`deleteDocument`](deleteDocument.md) | `projects:write` | `document.deleted` | yes |
| [`addProjectLink`](addProjectLink.md) | `projects:write` | `project_link.added` | (creates) |
| [`removeProjectLink`](removeProjectLink.md) | `projects:write` | `project_link.removed` | yes |
| [`logWork`](logWork.md) | `items:write`, any autonomy level | `worklog.logged` | (creates) |
| [`deleteWorklog`](deleteWorklog.md) | `items:write` | `worklog.deleted` | yes |
| [`eraseItem`](eraseItem.md) / [`eraseComment`](eraseComment.md) | owners and admins, people only | `item.erased` / `comment.erased` | yes |
| [`eraseDocument`](eraseDocument.md) / [`eraseProjectUpdate`](eraseProjectUpdate.md) | owners and admins, people only | `document.erased` / `project_update.erased` | yes |
| [`setErasureHold`](setErasureHold.md) | owners, people only | `project.erasure_hold_changed` | yes |
| [`erasePerson`](erasePerson.md) | owners and admins, people only | `actor.erased` | yes |
| [`startTimer`](startTimer.md) | `items:write`, any autonomy level | `timer.started` | no |
| [`stopTimer`](stopTimer.md) | `items:write`, any autonomy level | `worklog.logged`, `timer.stopped` | no |
| [`discardTimer`](discardTimer.md) | `items:write`, any autonomy level | `timer.stopped` | yes |
| [`createItemTemplate`](createItemTemplate.md) | `projects:write` | `item_template.created` | (creates) |
| [`updateItemTemplate`](updateItemTemplate.md) | `projects:write` | `item_template.updated` | last writer wins |
| [`deleteItemTemplate`](deleteItemTemplate.md) | `projects:write` | `item_template.deleted` | yes |
| [`createIntake`](createIntake.md) | `projects:write`; owners and admins | `intake.created` | (creates) |
| [`updateIntake`](updateIntake.md) | `projects:write`; owners and admins | `intake.updated` | last writer wins |
| [`deleteIntake`](deleteIntake.md) | `projects:write`; owners and admins | `intake.deleted` | yes |
| [`submitRequest`](submitRequest.md) | `requests:submit` | `request.submitted`, `request.message_added` | (creates) |
| [`addContactMessage`](addContactMessage.md) | `requests:submit` | `request.message_added`, `request.updated` | (creates) |
| [`replyToRequest`](replyToRequest.md) | `requests:reply` | `request.message_added`, `request.updated` | (creates) |
| [`addRequestNote`](addRequestNote.md) | `requests:write` | `request.note_added` | (creates) |
| [`setRequestState`](setRequestState.md) | `requests:write` | `request.updated` | last writer wins |
| [`assignRequest`](assignRequest.md) | `requests:write` | `request.updated` | last writer wins |
| [`acceptHeldSubmission`](acceptHeldSubmission.md) | `requests:write` | those of `submitRequest` or `addContactMessage` | no |
| [`declineHeldSubmission`](declineHeldSubmission.md) | `requests:write` | `held_submission.declined` | no |
| [`blockContact`](blockContact.md) | `requests:write`; owners and admins | `contact.blocked` / `contact.unblocked` | last writer wins |
| [`linkRequestItem`](linkRequestItem.md) / [`unlinkRequestItem`](unlinkRequestItem.md) | `requests:write` | `request.item_linked` / `request.item_unlinked` | yes |
| [`createAgent`](createAgent.md) | humans only | `actor.created` | (creates) |
| [`updateAgent`](updateAgent.md) | humans only | `agent.updated`, `token.revoked` | last writer wins |
| [`disableAgent`](disableAgent.md) / [`enableAgent`](enableAgent.md) | humans only | `actor.disabled`, `token.revoked`, `proposal.superseded` / `actor.enabled` | yes |
| [`pauseAgent`](pauseAgent.md) / [`resumeAgent`](resumeAgent.md) | humans only | `agent.paused` / `agent.resumed` | yes |
| [`createProposal`](createProposal.md) | `items:propose` | `proposal.created`, `proposal.superseded` | (creates) |
| [`approveProposal`](approveProposal.md) / [`rejectProposal`](rejectProposal.md) | `items:write`, humans only | `proposal.approved` / `proposal.rejected` | no |
| [`reopenProposal`](reopenProposal.md) | `items:write`, only the human who rejected it | `proposal.reopened` | no |
| [`updateWorkspaceSettings`](updateWorkspaceSettings.md) | `projects:write`, owners and admins | `settings.updated` | last writer wins |
| [`createField`](createField.md) | `projects:write`; owners and admins for workspace-wide fields | `field.created` | (creates) |
| [`updateField`](updateField.md) | `projects:write`, as `createField` | `field.updated` | last writer wins |
| [`reorderFields`](reorderFields.md) | `projects:write`, as `createField` | `field.updated` | last writer wins |
| [`archiveField`](archiveField.md) / [`unarchiveField`](unarchiveField.md) | `projects:write`, as `createField` | `field.archived` / `field.unarchived` | yes |
| [`createAutomation`](createAutomation.md) | `projects:write`; owners and admins; people only | `automation.created`, `actor.created` | (creates) |
| [`updateAutomation`](updateAutomation.md) | `projects:write`, as `createAutomation` | `automation.updated`, `actor.created` | last writer wins |
| [`deleteAutomation`](deleteAutomation.md) | `projects:write`, as `createAutomation` | `automation.deleted` | yes |
| [`createChangeSet`](createChangeSet.md) | `config:propose` (or `projects:write`) | `change_set.created` | (creates) |
| [`updateChangeSet`](updateChangeSet.md) / [`discardChangeSet`](discardChangeSet.md) | `config:propose` (or `projects:write`) | `change_set.updated` / `change_set.discarded` | last writer wins / yes |
| [`applyChangeSet`](applyChangeSet.md) | `projects:write`, owners and admins only | the steps' events, `change_set.applied` | conflicts on `config_version` |
| [`revertChangeSet`](revertChangeSet.md) | `projects:write`, owners and admins only | `change_set.created` | (creates) |
| [`inviteMember`](inviteMember.md) / [`revokeInvitation`](revokeInvitation.md) | owners and admins | `invitation.created` / `invitation.revoked` | (creates) / yes |
| [`changeMemberRole`](changeMemberRole.md) | owners and admins | `member.role_changed` | last writer wins |
| [`removeMember`](removeMember.md) | owners and admins, or the member | `member.removed`, `actor.disabled` | yes |
| [`watchItem`](watchItem.md) / [`unwatchItem`](unwatchItem.md) | `items:read`, humans only | `item.watch_changed` | yes |
| [`claimItem`](claimItem.md) / [`releaseClaim`](releaseClaim.md) | `items:write`, any autonomy level | `item.updated` | yes |
| [`addCriterion`](addCriterion.md) / [`updateCriterion`](updateCriterion.md) / [`removeCriterion`](removeCriterion.md) | `items:write` | `item.updated` | yes / per criterion / yes |
| [`setItemRecurrence`](setItemRecurrence.md) | `items:write` | `item.updated` | no |
| [`followProject`](followProject.md) / [`unfollowProject`](unfollowProject.md) | `projects:read`, humans only | `project.follow_changed` | yes |
| [`markNotificationsRead`](markNotificationsRead.md) | humans only | `notification.read` | yes |
| [`markNotificationsUnread`](markNotificationsUnread.md) | humans only | `notification.unread` | yes |
| [`archiveNotifications`](archiveNotifications.md) / [`unarchiveNotifications`](unarchiveNotifications.md) | humans only | `notification.archived`, `notification.unarchived` | yes |
| [`snoozeNotifications`](snoozeNotifications.md) / [`unsnoozeNotifications`](unsnoozeNotifications.md) | humans only | `notification.snoozed`, `notification.unsnoozed` | yes |
| [`setNotificationPreferences`](setNotificationPreferences.md) | humans only | `notification.preferences_changed` | last writer wins |
| [`setFavorites`](setFavorites.md) | humans only | `favorites.changed` | last writer wins |
| [`setPreferences`](setPreferences.md) | humans only | `preferences.changed` | last writer wins per key |

## Configuration

Some mutations change how the workspace is set up rather than its items: projects and their members, statuses, labels, cycles, releases, item templates, custom fields, teams and their members, initiatives and their projects, views, automations and the workspace settings. Their `x-meadowboard-mutation.config` says what they configure:

| Key | Meaning |
|---|---|
| `kind` | The configured entity: `settings`, `project`, `status`, `label`, `cycle`, `release`, `field`, `team`, `view`, `automation`, `item_template`, `intake` or `initiative`. |
| `op` | `create`, `update`, `delete`, or `member` for adding or removing a member of the entity. |
| `reversible` | Whether applying an inverse mutation restores everything the mutation changed. `false` when it also changes items that an inverse cannot put back, for example `deleteStatus`, which moves the status's items to another status. |

`config` is `null` for every other mutation, including those that change items, comments, members of the workspace, agents, proposals and personal settings. Every kind can be created by a mutation, except the workspace's `settings`, which always exist, and every configuration mutation needs `projects:write`.

| Kind | Create | Update | Delete | Member |
|---|---|---|---|---|
| `settings` | | `updateWorkspaceSettings` | | |
| `project` | `createProject` | `updateProject`, `archiveProject`, `unarchiveProject` | | `addProjectMember`, `removeProjectMember` |
| `status` | `createStatus` | `updateStatus` | `deleteStatus` (not reversible) | |
| `label` | `createLabel` | `updateLabel` | `deleteLabel` (not reversible) | |
| `cycle` | `createCycle` | `updateCycle` | `deleteCycle` (not reversible) | |
| `release` | `createRelease` | `updateRelease`, `shipRelease` (not reversible), `reopenRelease` | `deleteRelease` (not reversible) | |
| `field` | `createField` | `updateField`, `reorderFields`, `archiveField`, `unarchiveField` | | |
| `team` | `createTeam` | `updateTeam` | `deleteTeam` (not reversible) | `addTeamMember`, `removeTeamMember` |
| `view` | `createView` | `updateView` | `deleteView` | |
| `automation` | `createAutomation` | `updateAutomation` | `deleteAutomation` | |
| `item_template` | `createItemTemplate` | `updateItemTemplate` | `deleteItemTemplate` | |
| `intake` | `createIntake` | `updateIntake` | `deleteIntake` | |
| `initiative` | `createInitiative` | `updateInitiative` | `deleteInitiative` | `addInitiativeProject`, `removeInitiativeProject` |

Configuration mutations can also be drafted together as a change set ([`createChangeSet`](createChangeSet.md), `specs/change-sets.md`), which an owner or admin reviews and applies as a whole. Mutations whose `actors` is `[human]`, such as the automation mutations, can still be steps of a change set an agent or app drafts: like every step, they take effect only when an owner or admin applies it.

## Shared rules

- **Ids.** `client_mutation_id` and the id of every entity a mutation creates (`item_id`, `comment_id`, `attachment_id`, `proposal_id`, `change_set_id`, `project_id`, `status_id`, `label_id`, `cycle_id`, `release_id`, `field_id`, `team_id`, `view_id`, `automation_id`, `item_template_id`, `intake_id`, `request_id`, `message_id` (of a request's message), `note_id` (of a request's note), `initiative_id`, `agent_id`) are UUIDv7 values generated by the client, so later mutations in the same queue can refer to the new entity before the server confirms it. An id that already exists for a different entity is rejected with `mutation.id_conflict`.
- **Idempotency.** Resending a mutation with the same `client_mutation_id` returns the original result and changes nothing, for 90 days after it was first applied (`specs/events.md`, Retention). Because `client_mutation_id` is a UUIDv7, its timestamp says when the client created it: a mutation whose id is more than 90 days old and has no stored result is rejected with `mutation.too_old`, so a forgotten result can never lead to applying it a second time.
- **Versions.** A mutation's `version` changes when its args or effects change incompatibly. The server keeps accepting the previous version until the next specs minor release, and `<Name>Mutation.version` lists the versions it accepts.
- **Nulls.** In args, `null` clears a nullable field; an omitted field is left unchanged (or takes its documented default on create).
- **Text.** Text fields are NFC-normalised and trimmed of leading and trailing whitespace before validation. Lengths count Unicode code points.
- **Base.** `base.item_version` is the `version` of the target item the client saw. When it is given, a non-commutative mutation conflicts if someone else changed the fields it touches since then (see each page). Changes recorded with the same actor and `on_behalf_of` as the mutation are not conflicts: they are the client's own earlier mutations, which it queued on the same base. When `base` is omitted, the server applies the mutation without a three-way check (last writer wins). Clients that keep local state always send it, except for an item they created whose creation is not confirmed yet: it has no confirmed `version`, so they omit `base`.
- **No-ops.** A mutation that would not change anything (adding a label the item already has, setting the current status) is `applied` without an event. Its result carries the current `seq`, and the client confirms its optimistic entry from that result.
- **Proposals.** Item, comment and attachment mutations can be proposed instead of applied. Project, team, view, membership, status, label, cycle, release and item access mutations cannot: agents need autonomy level `auto` to use them.
- **Evidence.** Agents and apps may attach `evidence` (commits, pull requests, test results, links) to any mutation. It is stored with the resulting events or proposal and shown to reviewers. It never affects permission decisions.
- **Apps in the user's client.** When an app running in the client's app bridge asks for a mutation (`specs/app-bridge.md`), the client sets `via_app` to the app's actor id. The server then records the app as the actor and the user as `on_behalf_of`, and applies the mutation only when both the user's permissions and the app's granted scopes allow it. `via_app` is accepted only from a signed-in user's session, only for an app installed in the workspace, and never for mutations whose `actors` is `[human]`; otherwise the mutation is rejected with `permission.denied`.
- **Visibility.** An entity the actor may not see is reported exactly like one that does not exist (`<kind>.not_found`), so rejections never reveal confidential items.

## Autonomy

Each mutation has a risk level, `low` or `high`, in `x-meadowboard-mutation.risk` and on its page. Low-risk mutations add or remove things that are easy to see and undo: `createItem`, labels, custom field values, links, comments, attachments and `createProposal`. Everything else is high risk.

When an agent submits a mutation it has the scope for, its `autonomy_level` decides what happens:

| `autonomy_level` | Low risk | High risk |
|---|---|---|
| `propose` | proposal | proposal |
| `auto_low_risk` | applied | proposal |
| `auto` | applied | applied |

A proposal is created by the server and the result is `proposed`; a human approves or rejects it (`approveProposal`, `rejectProposal`). Actors whose token has `items:propose` but not the write scope always get a proposal. Apps are not limited by an autonomy level: an admin approved their scopes at install. The exception is an app acting for an agent that called one of its tools ([Acting for the caller](../app-manifest.md#acting-for-the-caller)): the agent's level applies. Claims (`claimItem`, `releaseClaim`) are never held back either: they say who is working on an item and change nothing about it. Neither is tracking time (`logWork`, `startTimer`, `stopTimer`, `discardTimer`, [`../time-tracking.md`](../time-tracking.md)). Mutations that cannot be proposed (projects, teams, views, members, statuses, labels, cycles, releases, item access) need `auto`; agent management is for humans only.

## Rejections

Every mutation can be rejected with these `reason_key`s, in addition to the ones on its page and in its `reasons`. Each one has an `en` message in `locales/`, which `locales/reasons_test.go` checks.

| `reason_key` | When |
|---|---|
| `mutation.unknown` | `name` is not a known mutation. |
| `mutation.version_unsupported` | The server does not accept this `version` of the mutation. |
| `mutation.not_implemented` | The mutation is in the spec but this server does not implement it yet. Answered with `501` and not stored (see [Transient answers](#transient-answers)). |
| `mutation.args_invalid` | The args do not match the mutation's args schema. The Problem's `detail` names the first failing field. |
| `mutation.id_conflict` | A client-generated id is already used by another entity. |
| `mutation.too_old` | The `client_mutation_id` was created more than 90 days ago and the server no longer has its result. The client drops the mutation. |
| `permission.scope_missing` | The token lacks a required scope. |
| `permission.denied` | The actor has the scopes but not the permission for this entity (for example a guest on a private project). |
| `agent.paused` | The actor is an agent that a person paused ([`pauseAgent`](pauseAgent.md)). Answered with `403`. |
| `project.archived` | The mutation would change an archived project or anything in it (only `unarchiveProject` is allowed). |
| `<kind>.not_found` | A referenced entity (`item`, `project`, `team`, `view`, `status`, `label`, `cycle`, `release`, `comment`, `attachment`, `proposal`) does not exist or is not visible to the actor. A status, label, cycle or release that must belong to the item's project is reported as `<kind>.not_in_project` instead when the mutation declares that reason, whether it is missing or in another project. |

Over HTTP (`POST /v1/mutations`) a rejection is an RFC 9457 problem document with the `reason_key`: `400` for the `mutation.*` reasons and `project.archived`, `403` for permission reasons, `404` for `<kind>.not_found` and `422` for other validation reasons. The status for each mutation-specific reason is listed in `x-meadowboard-mutation.reasons`. On the sync socket it is a `result` with status `rejected`. Either way, resending the mutation gives the same answer, except for the transient answers below.

`conflict` is a result status, not a rejection: the result then carries the current values of the conflicting fields in `current`.

## Size

A mutation, serialised as JSON, is at most 1 MiB. Clients check this before queueing it and refuse a larger mutation locally, reporting `problem.too_large` to the user without sending it. Over HTTP the server answers a larger body with `413` and `problem.too_large`, and a body that is not JSON with `415` (`problem.unsupported_media_type`) or `400` (`problem.bad_request`). None of these is stored; a client that gets one drops the mutation and reports it, because sending it again would get the same answer.

## Transient answers

Some answers say nothing about the mutation itself. The server stores no result for them, so resending the mutation later with the same `client_mutation_id` can be applied.

| Answer | The client… |
|---|---|
| `429` `problem.rate_limited` over HTTP, or a `rejected` result with that `reason_key` and `retry_after_seconds` on the sync socket | keeps the mutation queued with its optimistic effect, and resends it after `Retry-After` (or `retry_after_seconds`). |
| `401` `problem.unauthorized` over HTTP, or close code `4001` on the socket | keeps the queue and resends it once the user has signed in again. |
| `5xx` other than `501`, `workspace_unavailable`, a timeout or a lost connection | keeps the queue and resends it with backoff (`specs/sync/stream.md`, Keepalive and closing). |
| `501` `mutation.not_implemented` | rolls the mutation back like a rejection and tells the user this server can't do it yet, since an upgrade may take a long time. It may offer to send it again later. |

Queue order survives a deferral. Over HTTP the client sends one mutation at a time, so it simply stops at the deferred one. On the sync socket, once the server defers a mutation with `problem.rate_limited`, it answers every later mutation on that connection the same way, with the same or a later `retry_after_seconds`, until the client resends the deferred one. So a mutation never runs before an earlier one in the same queue, for example a `setStatus` before the `createItem` it depends on.
