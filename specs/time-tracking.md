# Time tracking

Status: draft for maintainer review.

The time people, agents and apps spend on items is kept as worklogs: some minutes on one item on one day, with an optional note. [`logWork`](mutations/logWork.md) writes one, [`deleteWorklog`](mutations/deleteWorklog.md) removes one, and `GET /v1/items/{itemId}/worklogs` lists an item's.

## Whose time it is

A worklog names both who logged the time and whose time it is:

| Field | Means |
|---|---|
| `actor_id`, `on_behalf_of_actor_id` | Who wrote the worklog, as for every other change. |
| `spent_by_actor_id` | Who spent the time: `actor_id`, or the principal the actor works for. |

A person's own worklogs name the person in both. An agent has two kinds of time to log. The time it worked itself is its own, and stays apart from the hours of the person it works for. The time that person worked, which they asked it to log ("put two hours on MDW-12 for me"), is the person's. The agent says which with `spent_by` in `logWork`. Nobody can log time as anyone else's.

## Timers

Instead of logging time by hand, a person can run a timer. They have at most one, on the item they are working on. The server keeps it, so it is the same on every device and keeps running when the client is closed.

- [`startTimer`](mutations/startTimer.md) starts it on an item.
- [`stopTimer`](mutations/stopTimer.md) stops it and logs the time since it started as a worklog.
- [`discardTimer`](mutations/discardTimer.md) stops it without logging anything.
- `GET /v1/timer` returns the running timer: the item and when it started, or `null`.

A timer always belongs to a person and measures their time. An agent or app acting for a person controls that person's timer, so "start a timer on MDW-12" works from an assistant, shows up in the client, and logs the time as the person's (`spent_by_actor_id`). An agent knows how long it worked itself and logs that with `logWork`. An app acting for itself has no timer and gets `permission.denied`.

A running timer is private. Nobody else, not even an owner or admin, can see that a person has one running; `timer.started` and `timer.stopped` are delivered only to that person. The worklog it leaves behind is seen by whoever can see the item, like any other.

The time is measured by the server's clock, from when it accepted `startTimer` to when it accepts `stopTimer`, and rounded to the nearest minute, but to at least one. One worklog holds at most a day, so a timer that ran for longer, usually because it was forgotten, can't be logged as it is: `stopTimer` is rejected with `timer.too_long`. The person discards it and logs the time they really spent.

Deleting an item removes the timers running on it, without events of their own. A timer on an item its person can no longer see counts as not running: `GET /v1/timer` returns `null`, and the person starting another timer replaces it. An agent may see less than the person it acts for, so it can't replace a timer it can't see: it gets `timer.already_running`. Timers are neither exported nor part of the sync snapshot: clients read theirs with `GET /v1/timer` and use the `timer.*` events as a hint to refresh.

## Timesheets

A timesheet adds up worklogs over a period. `GET /v1/timesheet` returns one row per person (or agent) and project, with the minutes of each day that has any and totals; `GET /v1/timesheet/entries` lists the worklogs behind it, each with its item's reference and title, for a detailed export. Both take the same parameters:

| Parameter | Means |
|---|---|
| `from`, `to` | The first and last day (`spent_on`), inclusive. Required, and at most 366 days in all. |
| `project_id` | Only these projects, up to 100, separated by commas. |
| `spent_by` | Only the time of these actors, up to 100, separated by commas. |

A timesheet covers the items the caller can see (`permissions.md`), including archived ones and those of archived projects. So two people can see different totals for the same period, and time on a confidential item is left out for everyone who can't see it. It is seen under the item's project as it is now, so time moves with an item to another project. Both need the `items:read` scope.

## Agents

No autonomy level holds back `logWork` or the timer mutations: they record time and change nothing about the item. An agent with `items:write` can therefore track time through the API or MCP even when it has to propose its other changes.
