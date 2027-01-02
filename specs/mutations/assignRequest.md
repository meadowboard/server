# assignRequest (version 1)

Give a request to someone on the team to answer, or unassign it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `AssignRequestArgs` in `specs/openapi/v1.yaml`. Requests are described in [`specs/requests.md`](../requests.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `request_id` | string (uuid) | yes | The request. |
| `assignee_actor_id` | string \| null (uuid) | yes | A person or agent of the workspace, or null to unassign. |

## Permissions

Scopes: `requests:write`. The actor must also be able to see the request, which needs `requests:read`; one it may not see is reported as not found.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `request.not_found` | The request does not exist or the actor cannot see it. |
| `request.assignee_not_member` | The assignee is not an active person or agent of the workspace. Apps and contacts can't be assigned. |
| `request.assignee_cannot_see` | The assignee may not see the request (`specs/requests.md`, Who sees what), for example a guest, or a member who isn't one of the intake's handlers. |

## Effects

Assigning the assignee it already has is applied without an event.

Events: `request.updated`.

## Concurrency

Last writer wins.

## Optimistic client effect

None: requests are read through the API (`specs/requests.md`).
