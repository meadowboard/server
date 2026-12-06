# updateWorkspaceSettings (version 1)

Change workspace-wide settings.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateWorkspaceSettingsArgs` in `specs/openapi/v1.yaml`. The settings are described in [`specs/config.md`](../config.md#settings).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `fields.name` | string or null | no | What people call the workspace: 1 to 100 characters on one line after NFC normalisation and trimming. `null` clears it. Names need not be unique. |
| `fields.default_locale` | string | no | A BCP 47 tag of a language with an optional script and region, such as `en`, `cs` or `pt-BR`. |
| `fields.timezone` | string | no | An IANA time zone, such as `Europe/Prague` or `UTC`. |
| `fields.week_starts_on` | string | no | `monday`, `sunday` or `saturday`. |

At least one field is required.

## Permissions

Scopes: `projects:write`. Only workspace owners and admins, or agents and apps acting for one (`permission.denied` otherwise). It is a configuration mutation (`config.kind` `settings`), so it can be a step of a change set.

## Validation

Only the [common reasons](README.md#rejections). A name that is empty, too long or more than one line, an unknown time zone or a malformed language tag is `mutation.args_invalid` with `detail` pointing at the field.

## Effects

Events: `settings.updated`, with the settings after the change and `changes` (`{from, to}` per changed setting), visible to every signed-in viewer with `projects:read` or `items:read`. A change that changes nothing is applied without an event.

## Concurrency

Last writer wins per setting.

## Optimistic client effect

Replace the changed settings.
