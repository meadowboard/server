# blockContact (version 1)

Block a contact, or unblock them. Everything a blocked contact submits is dropped without telling them.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `BlockContactArgs` in `specs/openapi/v1.yaml`. Contacts are described in [`specs/requests.md`](../requests.md#contacts).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `contact_actor_id` | string (uuid) | yes | The contact. |
| `blocked` | boolean | yes | `true` to block, `false` to unblock. |

## Permissions

Scopes: `requests:write`. The actor's role must be `owner` or `admin` (for an agent or app, the role of the person it acts for; an app acting for itself has the role `member`); anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed: agents at autonomy level `auto` apply it directly, and below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `contact.not_found` | There is no contact with this id. |

## Effects

Blocking drops new submissions from the contact and deletes their held ones. Their requests stay as they are, and the team can still reply. Blocking someone already blocked, or unblocking someone who isn't, is applied without an event.

Events: `contact.blocked` or `contact.unblocked`, with subject kind `contact` and no payload besides the contact's id. They reach owners and admins, with `requests:read`.

## Concurrency

Last writer wins.

## Optimistic client effect

None.
