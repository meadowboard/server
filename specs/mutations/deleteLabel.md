# deleteLabel (version 1)

Delete a label and remove it from every item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteLabelArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `label_id` | string (uuid) | yes | The label. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `label.not_found` | The label does not exist or the actor cannot see its project. |
| `label.group_not_empty` | The label is a group with labels in it. Move or delete them first. |

## Effects

Events: `label.deleted`.

`label.deleted` implies removal from every item; no per-item events are emitted and item versions do not change. Deleting a deleted label is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Remove the label and remove it from every local item, without changing their `version`.
