# discardChangeSet (version 1)

Drop an open change set without applying it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DiscardChangeSetArgs` in `specs/openapi/v1.yaml`. Change sets are described in [`specs/change-sets.md`](../change-sets.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `change_set_id` | string (uuid) | yes | The change set. |

## Permissions

Scopes: `config:propose`; `projects:write` also allows it. The change set's author, the person an agent drafted it for, and owners and admins may discard it; anyone else gets `change_set.not_found`. Guests may not. Never held back by an agent's autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `change_set.not_found` | The change set does not exist or the actor cannot see it. |
| `change_set.not_open` | The change set was already applied or discarded. |

## Effects

Events: `change_set.discarded`. The change set's status becomes `discarded` and its `version` goes up by one. It stays readable.

## Concurrency

Discarding twice is rejected with `change_set.not_open`; replays are caught by `client_mutation_id`.

## Optimistic client effect

None. Change sets are not part of the sync snapshot.
