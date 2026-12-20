# updateTeam (version 1)

Rename a team or change its description, colour or icon.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateTeamArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `team_id` | string (uuid) | yes | The team. |
| `fields.name` | string | no | 1–100 characters. |
| `fields.description_md` | string | no | At most 20000 characters. |
| `fields.color_token` | string | no | One of the colours of `createTeam`. |
| `fields.icon` | string \| null | no | One emoji, or null for the default icon. Plain text is rejected with `mutation.args_invalid`. |

`fields` holds only the fields to change, at least one. The key cannot be changed, because addresses use it.

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. Owners, admins and members of the team may use it; other callers are rejected with `permission.denied`.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.not_found` | The team does not exist or the caller cannot see it. |

## Effects

Events: `team.updated`, with only the fields that changed. A change to nothing is applied without an event.

## Concurrency

Last writer wins per field.

## Optimistic client effect

Set the fields on the team.
