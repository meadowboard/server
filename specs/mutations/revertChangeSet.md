# revertChangeSet (version 1)

Draft a change set that undoes an applied one.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RevertChangeSetArgs` in `specs/openapi/v1.yaml`. Change sets are described in [`specs/change-sets.md`](../change-sets.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `change_set_id` | string (uuid) | yes | The applied change set to undo. |
| `revert_change_set_id` | string (uuid) | yes | Id of the new change set, a client-generated UUIDv7. |
| `title` | string | yes | Title of the new change set. (1 to 200 characters) |

## Permissions

Scopes: `projects:write`. Humans only, and only workspace owners and admins (`permission.denied` otherwise).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `change_set.not_found` | The change set does not exist or the actor cannot see it. |
| `change_set.not_applied` | The change set is not `applied`. |
| `change_set.nothing_to_revert` | None of its steps can be undone. |

## Effects

Events: `change_set.created` for the new change set. Its steps are the original's `inverse_steps`, its author is the caller and `reverts_change_set_id` names the original. Nothing else changes: the new change set is previewed and applied like any other, so a revert finds conflicts with later changes through the normal step checks, and can itself be reverted.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None. Change sets are not part of the sync snapshot.
