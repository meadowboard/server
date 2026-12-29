# stopTimer (version 1)

Stop a person's timer and log the time it ran as theirs. The caller is that person, or an agent or app acting for them.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `StopTimerArgs` in `specs/openapi/v1.yaml`. Timers are described in [`../time-tracking.md`](../time-tracking.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item the timer runs on, so a client that missed a change doesn't stop a different timer. |
| `worklog_id` | string (uuid) | yes | Id of the new worklog, a client-generated UUIDv7. |
| `spent_on` | string (date) | yes | The day to log the time on. Clients send the day the timer was started, in the person's time zone. |
| `note` | string | no | Plain text on what the time went into, up to 2000 characters after trimming. Empty by default. |

## Permissions

As for [`startTimer`](startTimer.md).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the caller cannot see it. |
| `project.archived` | The item's project is archived. The timer can still be discarded. |
| `timer.not_running` | The person has no timer running on the item. |
| `timer.too_long` | The timer ran for more than 24 hours, the most one worklog can hold. |

## Effects

Creates a worklog of the person's time (`spent_by_actor_id`) with the minutes since the timer started, rounded to the nearest minute but at least 1, and removes the timer.

Events: `worklog.logged`, carrying the whole worklog, as for [`logWork`](logWork.md), then `timer.stopped`, delivered only to the person.

## Concurrency

Two devices stopping the same timer log its time once: the second is rejected with `timer.not_running`. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None: clients show the worklog once the server confirms it.
