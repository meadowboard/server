# updateField (version 1)

Rename a custom field, change its options or move it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateFieldArgs` in `specs/openapi/v1.yaml`. Fields are described in [`specs/fields.md`](../fields.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `field_id` | uuid | yes | |
| `fields.name` | string | no | 1–50 characters after trimming. |
| `fields.options` | array | no | The complete new list, for `select` and `multi_select` fields only. An option keeps its id when renamed or recoloured. |
| `fields.position` | integer | no | 0–10000. |

At least one field is required. The key and the type never change. Archived fields can be updated.

## Permissions

As [`createField`](createField.md) for the field's scope. Configuration kind `field`, op `update`.

## Validation

| Reason | When |
|---|---|
| `field.not_found` | The field doesn't exist or the caller can't see its project. |
| `project.archived` | The field's project is archived. |
| `field.option_in_use` | `options` leaves out an option that an item's value uses. |

## Effects

Events: `field.updated` with `changes` (`{from, to}` for `name`, `options` and `position`) and the new `version`. A change that changes nothing is applied without an event.

## Concurrency

Last writer wins per property.

## Optimistic client effect

Replace the changed properties.
