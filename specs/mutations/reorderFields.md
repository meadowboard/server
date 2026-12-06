# reorderFields (version 1)

Put the custom fields of one scope in a new order in a single step.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ReorderFieldsArgs` in `specs/openapi/v1.yaml`. Fields are described in [`specs/fields.md`](../fields.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `project_id` | uuid or null | no | The project whose fields to reorder. Absent or null for the workspace-wide fields. |
| `field_ids` | array of uuid | yes | 1–100 distinct fields of the scope, archived ones allowed, in their new order. |

The listed fields come first, in the given order. The scope's other fields follow in their current order (by position, then id). Every field of the scope then gets the position of its place in that order, from 0. Moving one field to the top therefore takes a list of one.

## Permissions

As [`createField`](createField.md) for the scope. Configuration kind `field`, op `update`.

## Validation

| Reason | When |
|---|---|
| `mutation.args_invalid` | `field_ids` is empty, has more than 100 entries or repeats a field (`detail` points at the repeat). |
| `project.not_found` | The project doesn't exist or the caller can't see it. |
| `project.archived` | The project is archived. |
| `field.not_found` | A listed field doesn't exist or belongs to another scope. `detail` points at it, e.g. `/field_ids/2`. |

## Effects

Events: one `field.updated` for every field whose position changed, with `changes.position` (`{from, to}`) and the field's new `version`. A reorder that moves nothing is applied without an event and leaves `config_version` as it is.

The fields of the scope are locked in id order, so concurrent reorders of one scope run one after the other.

## Concurrency

Last writer wins: the later reorder decides the whole order.

## Optimistic client effect

Apply the same order to the scope's fields: listed ones first, the rest after in their current order, positions from 0.

## Undo

In a change set, the inverse is a `reorderFields` that lists every field of the scope in its order just before the step.
