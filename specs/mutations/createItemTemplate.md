# createItemTemplate (version 1)

Create an item template in a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateItemTemplateArgs` in `specs/openapi/v1.yaml`. Templates are described in [`specs/item-templates.md`](../item-templates.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_template_id` | string (uuid) | yes | Id of the new template, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `name` | string | yes | Plain text, trimmed. (1–100 characters) |
| `title` | string | no | The title new items start with. Plain text, trimmed. (at most 500 characters, default empty) |
| `body_md` | string | no | The description new items start with. CommonMark plus GFM tables and task lists. Raw HTML is stripped on write. (at most 100000 characters, default empty) |
| `priority` | integer | no | 0 none, 1 urgent, 2 high, 3 medium, 4 low. (0–4, default `0`) |
| `estimate` | integer \| null | no | (0–1000, default none) Must be a value of the project's estimate scale. |
| `status_id` | string \| null (uuid) | no | The status new items start in, of the same project. (default none: the project's default status) |
| `assignee_actor_id` | string \| null (uuid) | no | Who new items are assigned to: an active actor of the workspace who can see the project, or null for nobody. (default none) |
| `label_ids` | array of string (uuid) | no | Labels of the same project, each at most once. (at most 50) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `item_template.name_taken` | The project already has a template with this name (compared case-insensitively). |
| `item_template.limit_reached` | The project already has 100 templates. |
| `label.not_in_project` | A label does not exist or belongs to another project. |
| `status.not_in_project` | `status_id` does not exist or belongs to another project. |
| `assignee.not_member` | The assignee is not an active actor of the workspace. |
| `assignee.cannot_see_item` | The assignee cannot see the project. |
| `label.is_group` | A label is a group; pick a label in it. |
| `label.group_conflict` | Two labels are in the same group. |
| `item.estimate_not_in_scale` | The estimate is not a value of the project's estimate scale (`specs/data-model.md`, Rules). |

## Effects

Events: `item_template.created`.

Configuration change (`specs/config.md`): kind `item_template`, reversible. Reverting deletes the template.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: templates are read through the API (`specs/item-templates.md`).
