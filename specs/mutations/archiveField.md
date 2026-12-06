# archiveField (version 1)

Archive a custom field. It keeps its values and its key, is hidden from people and accepts no new values.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ArchiveFieldArgs` in `specs/openapi/v1.yaml`. Fields are described in [`specs/fields.md`](../fields.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `field_id` | uuid | yes | |

## Permissions

As [`createField`](createField.md) for the field's scope. Configuration kind `field`, op `update`.

## Validation

| Reason | When |
|---|---|
| `field.not_found` | The field doesn't exist or the caller can't see its project. |
| `project.archived` | The field's project is archived. |

## Effects

Events: `field.archived` with the field's new `version`. A field that is already so is left alone, without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set `archived_at`.
