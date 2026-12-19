# deleteItemTemplate (version 1)

Delete an item template. Items created from it are not changed.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteItemTemplateArgs` in `specs/openapi/v1.yaml`. Templates are described in [`specs/item-templates.md`](../item-templates.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_template_id` | string (uuid) | yes | The template. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

Risk: **low**. This mutation cannot be proposed: agents at autonomy level `auto_low_risk` or `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item_template.not_found` | The template does not exist, has never existed, or the actor cannot see its project. |
| `project.archived` | The template's project is archived. |

## Effects

Events: `item_template.deleted`. Deleting a template that is already deleted is applied without an event.

Configuration change (`specs/config.md`): kind `item_template`, reversible. Reverting creates the template again with the same id and values.

## Concurrency

Commutative: deleting twice has the same result as deleting once.

## Optimistic client effect

None: templates are read through the API (`specs/item-templates.md`).
