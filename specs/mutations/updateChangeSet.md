# updateChangeSet (version 1)

Replace the title, rationale or steps of an open change set.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateChangeSetArgs` in `specs/openapi/v1.yaml`. Change sets are described in [`specs/change-sets.md`](../change-sets.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `change_set_id` | string (uuid) | yes | The change set. |
| `fields.title` | string | no | (1 to 200 characters) |
| `fields.rationale_md` | string or null | no | `null` clears it. (at most 20000 characters) |
| `fields.steps` | ChangeSetStep[] | no | Replaces every step, checked as in [`createChangeSet`](createChangeSet.md). (1 to 200 steps) |
| `fields.source` | ChangeSetSource or null | no | Replaces the [source](../change-sets.md#source), for example after the answers changed. `null` clears it. |

At least one field is required. `{"$new": "<alias>"}` placeholders work as in `createChangeSet`; an alias the change set already has keeps its id, so the new steps still name the same entities.

## Permissions

Scopes: `config:propose`; `projects:write` also allows it. The change set's author, the person an agent drafted it for, and owners and admins may change it; anyone else gets `change_set.not_found`. Guests may not. Never held back by an agent's autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `change_set.not_found` | The change set does not exist or the actor cannot see it. |
| `change_set.not_open` | The change set was applied or discarded. |
| `mutation.unknown` | A step names a mutation that is unknown or is not a configuration mutation. `detail` is `/fields/steps/<i>/name`. |
| `mutation.version_unsupported` | A step's version is not accepted. `detail` is `/fields/steps/<i>/version`. |
| `mutation.args_invalid` | A field or a step's args are invalid. `detail` points at it, for example `/fields/steps/0/args/name`. |

## Effects

Events: `change_set.updated`, carrying the whole change set after the change. Its `version` goes up by one. A change that changes nothing is applied without an event.

## Concurrency

Last writer wins: each update replaces the fields it names.

## Optimistic client effect

None. Change sets are not part of the sync snapshot.
