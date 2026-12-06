# applyChangeSet (version 1)

Apply every step of an open change set at once.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ApplyChangeSetArgs` in `specs/openapi/v1.yaml`. Change sets are described in [`specs/change-sets.md`](../change-sets.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `change_set_id` | string (uuid) | yes | The change set. |
| `expected_config_version` | integer | yes | The `config_version` the caller previewed against. |

## Permissions

Scopes: `projects:write`. Humans only, and only workspace owners and admins (`permission.denied` otherwise). A person may apply a change set they wrote themselves. Agents and apps never apply.

The steps run as the change set's author, acting for the person it was drafted for, with the applier's role, exactly as in a preview: the author must still be active and allowed to draft (`change_set.author_not_allowed`), hold each step's scopes (`config:propose` stands in for `projects:write`), and the applier must be allowed to make each change.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `change_set.not_found` | The change set does not exist or the actor cannot see it. |
| `change_set.not_open` | The change set was already applied or discarded. |
| `change_set.author_not_allowed` | The author or the person it drafted for was disabled, or the author may no longer draft. |
| `change_set.step_failed` | A step would be rejected. `detail` is `/steps/<i>`; a preview gives the step's own reason. Nothing is applied and the change set stays `open`. |

## Effects

Events: the events of every step, in order, followed by `change_set.applied` (visible to the author, owners and admins). The steps' events are attributed to the author and the person it drafted for, and their `mutation` names this `applyChangeSet` mutation. The change set becomes `applied` with `applied_by_actor_id`, `applied_at` and `applied_config_version`.

Everything happens in one transaction: either every step is applied, or none is. `config_version` goes up by exactly one for the whole change set.

## Concurrency

The result is `conflict`, with `current.config_version`, when the workspace's `config_version` is not `expected_config_version`: the configuration changed since the preview. Preview again and apply with the new version. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None. The steps' events reach clients through the stream once applied.
