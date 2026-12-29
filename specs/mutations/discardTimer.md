# discardTimer (version 1)

Stop a person's timer without logging any time. The caller is that person, or an agent or app acting for them.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DiscardTimerArgs` in `specs/openapi/v1.yaml`. Timers are described in [`../time-tracking.md`](../time-tracking.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `item_id` | string (uuid) | yes | The item the timer runs on. |

## Permissions

Scopes: `items:write`. The same callers as for [`startTimer`](startTimer.md), but the caller needs no access to the item, so a timer can always be discarded.

Risk: **low**. This mutation cannot be proposed, and no autonomy level holds it back (see [Autonomy](README.md#autonomy)).

## Validation

Only the [common reasons](README.md#rejections).

## Effects

Removes the timer.

Events: `timer.stopped` with a null `worklog_id`, delivered only to the person. When they have no timer running on the item, the mutation is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None: clients remove the timer once the server confirms.
