# updateLabel (version 1)

Rename, recolour or describe a label.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateLabelArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `label_id` | string (uuid) | yes | The label. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–50 characters) |
| `fields.color` | `gray` \| `red` \| `orange` \| `yellow` \| `green` \| `teal` \| `blue` \| `purple` \| `pink` | no | Colour token. Clients map it to theme colours that meet the contrast rules. |
| `fields.description` | string | no | What the label means. Plain text; empty clears it. (at most 500 characters) |
| `fields.parent_label_id` | string \| null (uuid) | no | The label group to move the label into, or null to make it a top-level label. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `label.not_found` | The label does not exist or the actor cannot see its project. |
| `label.name_taken` | The project already has a label with this name (compared case-insensitively). |
| `label.parent_invalid` | The group is the label itself, is in another project, is in a group itself or is on items, or the label is a group with labels in it. |

## Effects

Events: `label.updated`.

Moving a label into a group doesn't change items: an item that already carries several labels of the group keeps them until one is added again with `addLabel`.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields.
