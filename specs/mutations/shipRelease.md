# shipRelease (version 1)

Mark a release as released.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ShipReleaseArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `release_id` | string (uuid) | yes | The release. |
| `move_unfinished_to` | string \| null (uuid) | no | An unreleased release of the same project that items not in a done or cancelled status move to. Null takes them out of any release. Omitted: they stay in this release. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `release.not_found` | The release does not exist or the actor cannot see its project. |
| `release.target_invalid` | `move_unfinished_to` is this release, is released, belongs to another project or does not exist. |

## Effects

Events: `release.updated` (`released_at` from null to the server's time), and `item.updated` (`release_id`) for every moved item, before it.

Unfinished items are those whose status is not in the `done` or `cancelled` category. They are moved whoever may see them, as the project's release planning is not limited to what the actor sees; each `item.updated` is delivered only to those who may see that item. Shipping a release that is already released is applied without an event, and does not move anything.

## Concurrency

Last writer wins.

## Optimistic client effect

Set `released_at` on the local release to the current time. If `move_unfinished_to` is given, set `release_id` on every local item of the release whose status is not done or cancelled. The server's events replace these values.
