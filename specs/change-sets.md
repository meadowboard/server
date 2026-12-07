# Configuration change sets (draft)

Status: draft for maintainer review.

A change set is a list of configuration changes drafted together, reviewed together and applied together. It is how an agent sets up or reshapes a workspace without being allowed to change it: the agent drafts, an owner or admin reads the steps and applies them. Change sets are separate from proposals, which hold one change to one item.

## Steps

A change set holds 1 to 200 steps, applied in order. Each step is an ordinary configuration mutation, `{name, version, args}`, exactly as it would be submitted on its own: one whose `x-meadowboard-mutation.config` is not null (`specs/mutations/README.md`, Configuration). Nothing can be configured in a change set that cannot be configured through the catalogue, and `GET /v1/config/schema` describes every step an author can use (`specs/config.md`).

## Ids

Entities a step creates get ids like any other: UUIDv7 values that a later step can name. Because generating UUIDv7 values is awkward for language models, wherever a step's args expect an id, `{"$new": "<alias>"}` may stand in for it. When the change set is stored, the server replaces every alias with one new UUIDv7, the same alias with the same id across all steps, and records the mapping in the change set's `aliases`. The stored steps hold only real ids. A JSON object can never be a valid id, so the replacement needs no knowledge of the args schemas.

## Source

A change set rendered from a playbook (`specs/playbooks.md`) can record where it came from in `source`: the `playbook_id`, the `playbook_version` and the `answers` given to `renderPlaybook`. Clients use it to name the playbook on the review screen and to let someone change the answers, render again and replace the steps and source with `updateChangeSet`. The server stores it as the author gives it and does not check it against the playbook or the steps, which the author may have adjusted, so it is a description, not a guarantee: reviewers judge the steps. A change set made by `revertChangeSet` has no source.

## Lifecycle

| Status | Meaning |
|---|---|
| `open` | Drafted and waiting for review. |
| `applied` | An owner or admin applied every step (see [Apply](#apply)). It can be undone (see [Revert](#revert)). |
| `discarded` | Its author or an owner or admin dropped it. |

A change set is created with `createChangeSet`, changed with `updateChangeSet` and dropped with `discardChangeSet`, which its author, the person an agent drafted it for, and owners and admins may do while it is `open`. Drafting checks that each step names a configuration mutation and that its args match the schema; whether the steps fit the current configuration is checked when the change set is previewed and applied.

## Preview

`POST /v1/change-sets/{id}/preview` (`previewChangeSet`, MCP tool `preview_change_set`) shows what applying an open change set would do now, and changes nothing. The server opens a transaction, runs every step through the same code that applying uses, reports what happened and rolls everything back, so preview and apply cannot disagree.

Steps run as the change set's author, acting for the person it was drafted for, with the role of the caller: the author vouches for the change, the person previewing or applying it must be allowed to make it. So an owner or admin sees what their applying would do, while a member previewing their own draft may see steps that only an admin can apply. The author's token must still have `config:propose` or `projects:write`, and the author and that person must still be active; otherwise the preview answers `change_set.author_not_allowed`. For each step, the author also needs the scopes the step's mutation needs, with `config:propose` standing in for `projects:write`.

The result (`ChangeSetPreview`) carries the `config_version` it ran against, whether every step would succeed (`ok`), and for each step:

| Field | Holds |
|---|---|
| `status` | `ok`, or `rejected` with the `reason_key` (and `detail`) the mutation would be rejected with, and a `title` that says it in words, in the language `Accept-Language` asks for, as a problem's title does. |
| `irreversible` | The step's mutation is not reversible (`config.reversible` is false). |
| `items_affected` | How many items the step would change, for example by moving them off a deleted status. |
| `effects` | The configuration events the step would record (`label.created`, `status.updated`…), with their payloads. |

A rejected step is rolled back on its own and the preview goes on, so the author sees every problem at once; later steps that need what it would have created are rejected too. Previewing assigns event sequence numbers that are then rolled back, which leaves gaps in `seq`; consumers already tolerate gaps (`specs/events.md`).

## Apply

An owner or admin applies an open change set with `applyChangeSet`, passing the `config_version` of their preview. In one transaction the server locks the configuration version and answers `conflict` (with the current version) if it changed since; then it runs every step exactly as a preview does, as the author with the applier's role; then it bumps `config_version` once, marks the change set `applied` with who applied it, when, and the resulting version, and records `change_set.applied`.

The change set keeps what each step did in that run as `applied_steps`: for each step its `index`, `name`, `irreversible`, `items_affected` and `effects`, exactly as a preview reports them. An applied change set can no longer be previewed, so this is how it is shown afterwards. A deletion's event names only what was deleted; its previous values are in `inverse_steps`. `applied_steps` is null until the change set is applied, and for change sets applied before servers kept it.

If any step would be rejected, nothing is applied, the change set stays `open`, and the result is `change_set.step_failed` with the step in `detail`; a preview shows the step's own reason. The steps' events are attributed to the author, acting for the person the change set was drafted for, and their `mutation` names the `applyChangeSet` mutation, so the audit trail shows both who proposed each change and that it came in through the change set.

## Revert

When a change set is applied, the server works out, for each step and from the state just before it, the steps that undo it, and stores them last step first as the change set's `inverse_steps`:

| Step | Undone by |
|---|---|
| create | delete with the same id (`archiveProject` for a project) |
| update | the same update with the previous value of every field it set (`reorderFields`: a `reorderFields` listing the scope's fields in their previous order) |
| delete | create with the same id and previous values (a team also gets its members back, a shipped release is shipped again) |
| add or remove a member | the opposite |
| archive or ship | unarchive or reopen, and the other way round |

`revertChangeSet` (owners and admins) drafts a new change set from those steps, with `reverts_change_set_id` naming the original. It is previewed and applied like any other, so later changes that conflict show up as rejected steps, and a revert can itself be reverted.

Undoing restores configuration, not item data a destructive step changed: `deleteStatus` moves the status's items, and bringing the status back does not move them back. Such steps are not `reversible` and previews flag them. A deleted built-in status without a name of its own cannot be recreated, and nothing outside change sets is undone: app installs, invitations and provider settings.

## Who sees and writes them

- Drafting needs the `config:propose` scope, or `projects:write`, which also allows it. Sessions have both; tokens get them explicitly. Guests cannot draft. Drafting is never held back by an agent's autonomy level, because it changes nothing.
- Owners and admins see every change set. Anyone else sees only the ones they wrote, whether directly or through an agent acting for them. A change set the caller cannot see is `change_set.not_found`.
- Reading needs `config:propose` or `projects:write`: `GET /v1/change-sets` (`listChangeSets`, MCP tool `list_change_sets`), newest first and optionally filtered by `status`, and `GET /v1/change-sets/{id}` (`getChangeSet`, MCP tool `get_change_set`).
- `change_set.*` events reach the same people, and only tokens with `config:propose` or `projects:write`. Owners and admins are notified when someone who can't apply drafts a change set, and the person it was drafted for when it is applied or discarded (`specs/notifications.md`).

Change sets are not part of the sync snapshot: they are read online.
