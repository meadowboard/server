# createField (version 1)

Define a custom field for the workspace or one project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateFieldArgs` in `specs/openapi/v1.yaml`. Fields are described in [`specs/fields.md`](../fields.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `field_id` | uuid | yes | Client-generated UUIDv7. |
| `project_id` | uuid or null | no | The project. Absent or `null` for a workspace-wide field. |
| `key` | string | yes | `^[a-z][a-z0-9_]{0,31}$`. Never changes. |
| `name` | string | yes | 1–50 characters after trimming. |
| `type` | string | yes | `text`, `number`, `date`, `checkbox`, `url`, `select`, `multi_select` or `actor`. Never changes. |
| `options` | array | for `select` and `multi_select` | `{id, name, color}` each, at most 100, with unique ids and names. Not allowed for other types. |

## Permissions

Scopes: `projects:write`. A workspace-wide field needs a workspace owner or admin, or an agent or app acting for one (`permission.denied` otherwise); a project's field needs someone who may manage the project. Configuration kind `field`, op `create`.

## Validation

| Reason | When |
|---|---|
| `project.not_found` | The project doesn't exist or the caller can't see it. |
| `project.archived` | The project is archived. |
| `field.key_taken` | A field the new one would clash with has the key, archived or not (`specs/fields.md`). |
| `field.limit_reached` | The scope already has 100 fields. |

Missing or unexpected options, and repeated option ids or names, are `mutation.args_invalid` with `detail` pointing at `/options` or the option.

## Effects

Events: `field.created` with the field. It goes last in its scope.

## Concurrency

Creates; ids never conflict.

## Optimistic client effect

Add the field.
