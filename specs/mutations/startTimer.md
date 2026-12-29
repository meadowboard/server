# startTimer (version 1)

Start a person's timer on an item: the caller's own, or that of the person an agent or app acts for.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `StartTimerArgs` in `specs/openapi/v1.yaml`. Timers are described in [`../time-tracking.md`](../time-tracking.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item the person starts working on. |

## Permissions

Scopes: `items:write`. A person controls their own timer, and an agent or app the timer of the person it acts for; an app acting for itself is rejected with `permission.denied`. The caller must be able to see the item; one it may not see is reported as `item.not_found`. Guests can't start timers, because they can't log time.

Risk: **low**. This mutation cannot be proposed, and no autonomy level holds it back (see [Autonomy](README.md#autonomy)).

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `item.not_found` | The item does not exist or the caller cannot see it. |
| `project.archived` | The item's project is archived. |
| `timer.already_running` | The person's timer is running on another item. Stop or discard it first. |

## Effects

The timer runs from the time the server accepts the mutation.

Events: `timer.started`, delivered only to the person. Starting the timer on the item it already runs on is applied without an event and does not restart it. When a person starts a timer while their old one is on an item they can no longer see, it is replaced.

## Concurrency

A person has at most one timer, so of two devices starting one on different items at the same time, the second is rejected with `timer.already_running`.

## Optimistic client effect

None: clients show the timer once the server confirms it.
