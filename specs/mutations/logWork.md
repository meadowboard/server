# logWork (version 1)

Log time spent on an item.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `LogWorkArgs` in `specs/openapi/v1.yaml`.

A worklog records that someone spent some minutes on an item on one day, with an optional note. People log their own time, by hand or by stopping a timer. An agent or app logs the time it spent itself, or the time the person it works for spent ([`../time-tracking.md`](../time-tracking.md)). `GET /v1/items/{itemId}/worklogs` lists an item's worklogs, the latest day first, with `total_minutes` for the whole item.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `worklog_id` | string (uuid) | yes | Id of the new worklog, a client-generated UUIDv7. |
| `item_id` | string (uuid) | yes | The item. |
| `minutes` | integer | yes | 1–1440: at most one day per entry. |
| `spent_on` | string (date) | yes | The day the time was spent, in the workspace's calendar. Any day, past or future. |
| `note` | string | no | Plain text on what the time went into, up to 2000 characters after trimming. Empty by default. |
| `spent_by` | `actor` or `principal` | no | Whose time it is: `actor` (the default) is the caller, `principal` is the person the caller acts for. The same when a person logs their own time. |

## Permissions

Scopes: `items:write`. The actor must be able to see the item; one it may not see is reported as `item.not_found`. Guests can't log time.

Risk: **low**. This mutation cannot be proposed, and no autonomy level holds it back: a worklog changes nothing about the item (see [Autonomy](README.md#autonomy)).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `project.archived` | The item's project is archived. |

## Effects

Events: `worklog.logged`, carrying the whole worklog. It is delivered to whoever can see the item, like a comment.

Worklogs are not edited: to correct one, delete it with [`deleteWorklog`](deleteWorklog.md) and log it again. Deleting an item deletes its worklogs without events of their own. A worklog moves with its item to another project.

Worklogs are not part of the sync snapshot. Clients read them with `GET /v1/items/{itemId}/worklogs` and use `worklog.*` events on the stream as a hint to refresh.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: clients show the worklog once the server confirms it.
