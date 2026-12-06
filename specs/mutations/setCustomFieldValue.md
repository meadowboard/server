# setCustomFieldValue (version 1)

Set or clear the value of a custom field on an item: one an app declares, or one defined in the workspace (`specs/fields.md`).

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetCustomFieldValueArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `app` | string | yes | The field's namespace: the manifest id of the app that defines it, e.g. `com.example.files` (at most 200 characters), or `workspace` for a field defined in the workspace. |
| `key` | string | yes | The field key from the app's manifest, or the workspace field's key. |
| `value` | string \| number \| boolean \| array \| null | yes | The new value, matching the field's type, or null to clear it. App fields: string: at most 2000 characters. number: a finite number. boolean. date: `YYYY-MM-DD`. url: an `https` URL of at most 2048 characters. enum: one of the field's option values. Workspace fields: `text` as a string of at most 2000 characters, `number`, `date`, `checkbox` as a boolean, `url` as for apps, `select` as one option id, `multi_select` as a non-empty array of distinct option ids, `actor` as the id of an existing actor. |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `custom_field.not_found` | No installed app with id `app` declares a field `key`, or for `workspace` no field with `key` applies to the item's project (neither a workspace-wide field nor one of the project's), and the value is not null. A value left over from a field the app removed from its manifest, or from a project the item moved out of, can only be cleared. |
| `custom_field.read_only` | The app has been uninstalled, or the workspace field is archived; its values stay readable but cannot change. |
| `custom_field.value_invalid` | `value` does not match the field's type, or is not one of its options. After a manifest update changes a field's type, old values can only be replaced or cleared. |
| `custom_field.namespace_not_allowed` | An app tried to set a field of another app. |

## Effects

Events: `item.updated`.

Apps may set only their own fields, so not workspace fields. Humans and agents may set any installed app's fields and the workspace's fields. Setting the current value is applied without an event. The event records the change as `payload.changes.custom_fields: { "<app>": { "<key>": { "from": …, "to": … } } }`, with `null` for a missing value.

## Concurrency

Conflicts if the same `app` and `key` changed after `base.item_version`. Changes to other fields do not conflict.

## Optimistic client effect

Set `custom_fields[app][key]` to `value`, or remove the key when `value` is null (and remove `custom_fields[app]` when it becomes empty).
