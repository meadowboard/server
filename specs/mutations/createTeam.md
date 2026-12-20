# createTeam (version 1)

Create a team.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateTeamArgs` in `specs/openapi/v1.yaml`. Teams are described in [`../teams.md`](../teams.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `team_id` | string (uuid) | yes | Id of the new team, a client-generated UUIDv7. |
| `key` | string | yes | Short key such as `WEB`: 2–10 upper-case letters or digits, starting with a letter. Unique among teams. |
| `name` | string | yes | 1–100 characters. |
| `description_md` | string | no | What the team does. Default: empty. (at most 20000 characters) |
| `color_token` | string | no | One of `gray`, `red`, `orange`, `yellow`, `green`, `teal`, `blue`, `purple`, `pink`. Default: `gray`. |
| `icon` | string \| null | no | One emoji shown next to the team name, possibly a sequence such as a flag or a skin-tone variant, or null for the default icon. Plain text is rejected with `mutation.args_invalid`. (default null) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it.

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `team.key_taken` | Another team has the key. |

## Effects

Events: `team.created`.

The caller joins the team: its principal, and the acting agent or app when it acts for someone. `team.created` carries the team with these members, and no `team.member_added` events are emitted for them.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the team with the caller as its member.
