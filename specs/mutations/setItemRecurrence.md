# setItemRecurrence (version 1)

Make an item repeat, change how it repeats, or stop it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `SetItemRecurrenceArgs` in `specs/openapi/v1.yaml`.

A recurring item is one piece of work that comes back on a schedule, such as a weekly report or a monthly invoice run. Only one occurrence is open at a time: when it is done or cancelled, the server creates the next one, due on the next day of the schedule, and the recurrence moves to it. Nothing piles up while an occurrence stays open.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item. |
| `recurrence` | object \| null | yes | How the item repeats, or `null` to stop it. |
| `recurrence.frequency` | string | yes | `daily`, `weekly`, `monthly` or `yearly`. |
| `recurrence.interval` | integer | no | Every how many days, weeks, months or years. (1–99, default 1) |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

Risk: **low**. Agents apply it directly at autonomy level `auto_low_risk` or `auto`, and apps always do; below that, and for any actor with `items:propose` but not the write scope, the server creates a proposal and the result is `proposed`. See [Autonomy](README.md#autonomy).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the actor cannot see it. |
| `item.archived` | The item is archived. |
| `item.recurrence_needs_due_day` | `recurrence` is not null and the item has no `due_on`: the schedule counts from the due day. |

## Effects

Events: `item.updated`, with `changes.recurrence`.

Sets the item's `recurrence` to the rule with `anchor_on` set to the item's `due_on`. Setting the rule the item already has (same frequency and interval) is applied without an event. `null` clears it.

The schedule's days are `anchor_on` plus a whole number of intervals. A monthly or yearly day that a month doesn't have falls on that month's last day, and the next one goes back to the anchor's day: an item anchored on 31 January is due on 28 or 29 February, then 31 March.

## The next occurrence

When `setStatus` moves an item that has a `recurrence` into a status whose category is `done` or `cancelled`, the server, in the same transaction and as the same actor:

1. Moves the recurrence off the item: its `item.updated` holds `changes.recurrence` with `to: null` next to the status change.
2. Creates the next occurrence, with `item.created`:
   - Copied: `title`, `body_md`, `priority`, `assignee_actor_id`, `label_ids`, `estimate`, `parent_item_id`, `confidential` and the explicit access list (each grant with its `item.access_granted`), and the `recurrence` itself.
   - `due_on` is the first day of the schedule that is after the finished occurrence's `due_on` and not before today in the workspace's time zone, so an occurrence finished late doesn't create one that is already overdue. `start_on`, if set, keeps its distance from `due_on`.
   - `status_id` is the project's first `todo` status, and the item goes to the end of the project's order like any new item.
   - Not copied: comments, attachments, links, time logged, acceptance criteria, custom field values, the cycle, the release, the embargo and the claim.

Moving the finished item back to an open status doesn't create another occurrence or bring its recurrence back.

Changing an item's `due_on` with `updateItemFields` moves `anchor_on` to the new day, and clearing `due_on` clears the recurrence; both are recorded in the same `item.updated`.

## Concurrency

Conflicts if `recurrence` changed after `base.item_version`.

## Optimistic client effect

Set `recurrence` to the rule with `anchor_on` set to the item's `due_on`, or to `null`. The next occurrence appears when the server's events arrive.
