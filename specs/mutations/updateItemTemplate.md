# updateItemTemplate (version 1)

Change an item template.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateItemTemplateArgs` in `specs/openapi/v1.yaml`. Templates are described in [`specs/item-templates.md`](../item-templates.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_template_id` | string (uuid) | yes | The template. |
| `fields` | object | yes | Only the fields to change. |
| `fields.name` | string | no | (1–100 characters) |
| `fields.title` | string | no | (at most 500 characters) |
| `fields.body_md` | string | no | (at most 100000 characters) |
| `fields.priority` | integer | no | (0–4) |
| `fields.estimate` | integer \| null | no | (0–1000) Must be a value of the project's estimate scale. |
| `fields.status_id` | string \| null (uuid) | no | A status of the same project, or null for the project's default. |
| `fields.assignee_actor_id` | string \| null (uuid) | no | Who new items are assigned to: an active actor of the workspace who can see the project, or null for nobody. |
| `fields.label_ids` | array of string (uuid) | no | Replaces the template's labels. (at most 50) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item_template.not_found` | The template does not exist or the actor cannot see its project. |
| `project.archived` | The template's project is archived. |
| `item_template.name_taken` | The project already has another template with this name (compared case-insensitively). |
| `label.not_in_project` | A label does not exist or belongs to another project. |
| `status.not_in_project` | `status_id` does not exist or belongs to another project. |
| `assignee.not_member` | The assignee is not an active actor of the workspace. |
| `assignee.cannot_see_item` | The assignee cannot see the project. |
| `label.is_group` | A label is a group; pick a label in it. |
| `label.group_conflict` | Two labels are in the same group. |
| `item.estimate_not_in_scale` | The estimate is not a value of the project's estimate scale (`specs/data-model.md`, Rules). |

## Effects

Events: `item_template.updated`, with the changed fields. A change that changes nothing is applied without an event.

Configuration change (`specs/config.md`): kind `item_template`, reversible. Reverting puts the changed fields back.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

None: templates are read through the API (`specs/item-templates.md`).
