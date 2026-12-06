# updateAutomation (version 1)

Change an automation, or take it over.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateAutomationArgs` in `specs/openapi/v1.yaml`. Automations are described in [`specs/automations.md`](../automations.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `automation_id` | uuid | yes | The automation. |
| `fields` | object | yes | Any of `name`, `enabled`, `trigger` and `actions`, with the rules of `createAutomation`. `trigger` and `actions` are replaced whole. May be empty. |

## Permissions

As [`createAutomation`](createAutomation.md). Configuration kind `automation`, op `update`.

## Validation

| Reason | When |
|---|---|
| `automation.not_found` | The automation doesn't exist or the caller can't see it. |
| `filter.invalid` | As `createAutomation`. |
| `automation.action_invalid` | As `createAutomation`. |

## Effects

`run_as_actor_id` is set to the person who applies the mutation, and that person's Automations agent is created if needed (`actor.created`). So an update with empty `fields` by another owner or admin makes the automation run for them.

Setting `enabled` to `true` clears `disabled_reason`. An update that changes nothing, `run_as_actor_id` included, is applied without an event.

Events: `automation.updated` with the changed fields, `{from, to}` each, and the new `version`.

## Concurrency

Not commutative: the last writer wins.

## Optimistic client effect

Apply the changed fields.
