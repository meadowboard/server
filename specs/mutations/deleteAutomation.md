# deleteAutomation (version 1)

Delete an automation.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DeleteAutomationArgs` in `specs/openapi/v1.yaml`. Automations are described in [`specs/automations.md`](../automations.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `automation_id` | uuid | yes | The automation. |

## Permissions

As [`createAutomation`](createAutomation.md). Configuration kind `automation`, op `delete`.

## Validation

| Reason | When |
|---|---|
| `automation.not_found` | The automation doesn't exist or the caller can't see it. |

## Effects

Events: `automation.deleted`. Events the automation caused keep its id.

## Concurrency

Commutative: it touches no item, and a second delete finds nothing (`automation.not_found`).

## Optimistic client effect

Remove the automation.
