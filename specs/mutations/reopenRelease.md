# reopenRelease (version 1)

Mark a released release as not released.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ReopenReleaseArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `release_id` | string (uuid) | yes | The release. |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `release.not_found` | The release does not exist or the actor cannot see its project. |

## Effects

Events: `release.updated` (`released_at` back to null). Items that were moved when it shipped stay where they are. Reopening an unreleased release is applied without an event.

## Concurrency

Last writer wins.

## Optimistic client effect

Set `released_at` on the local release to null.
