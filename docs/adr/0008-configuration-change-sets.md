# 8. Configuration changes are grouped into change sets

Status: accepted

## Context

Setting up or reshaping a workspace takes many configuration changes at once: a project, its statuses and labels, a team, a few views. An agent that helps with this should be able to prepare the whole change without being allowed to make it, and a person should review it as one unit, see what it would do, apply it, and undo it.

Proposals already hold changes for review, but each proposal is one mutation on one item: its visibility, superseding rules and conflict check (`base_item_version`) all hang off that item. Workspace-wide, ordered groups of changes don't fit any of them.

## Decision

- A change set is its own resource (`change_sets` table, `ChangeSet` schema), separate from proposals. It shares their convention that changes are applied as the author, with the human who applied them recorded.
- Its steps are ordinary configuration mutations from the catalogue (ADR 0007), stored as `{name, version, args}` and validated against each mutation's args schema when the change set is drafted. There is no second way to describe a configuration change.
- Drafting needs a new scope, `config:propose` (`projects:write` also allows it), and is never held back by an agent's autonomy level, because it changes nothing. Only human owners and admins will apply change sets.
- Wherever a step expects an id, `{"$new": "<alias>"}` may stand in for it. The server replaces every alias with one new UUIDv7 when the change set is stored, keeps only real ids in the steps, and records the mapping. A JSON object can never be a valid id, so this needs no schema knowledge, and authors that cannot produce UUIDv7 values reliably, such as language models, can still chain steps.
- Change sets and their events are visible to owners, admins and the author (including the person an agent drafted for). They are not part of the sync snapshot.

## Consequences

- Preview, apply and revert can be built on the same handlers that apply each mutation on its own, so a change set can never do something its steps could not.
- Steps are checked against the current configuration only when previewed or applied; a draft may go stale, and apply will say so.
- A new configuration mutation is usable in change sets as soon as it is in the catalogue.
