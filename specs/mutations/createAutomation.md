# createAutomation (version 1)

Create an automation for the workspace or one project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateAutomationArgs` in `specs/openapi/v1.yaml`. Automations are described in [`specs/automations.md`](../automations.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `automation_id` | uuid | yes | Client-generated UUIDv7. |
| `project_id` | uuid or null | no | The project. Absent or `null` for every project. |
| `name` | string | yes | 1–100 characters after trimming. |
| `enabled` | boolean | no | Default `true`. |
| `trigger` | `AutomationTrigger` | yes | `specs/automations.md`, Trigger. |
| `actions` | array of `AutomationAction` | yes | 1–5. `specs/automations.md`, Actions. |

## Permissions

Scopes: `projects:write`. Workspace owners and admins only, for a project's automation too, signed in with a session: an access token can't stand in, because the person gets an Automations agent (`permission.denied` otherwise). `actors` is `[human]`: agents and apps propose it in a change set, where it takes effect when an owner or admin applies the change set. Configuration kind `automation`, op `create`.

## Validation

| Reason | When |
|---|---|
| `project.not_found` | The project doesn't exist or the caller can't see it. |
| `project.archived` | The project is archived. |
| `filter.invalid` | The trigger's filter is invalid; `detail` is the pointer under `/trigger/filter`. |
| `automation.action_invalid` | An action can never work: its args don't fit the mutation, a placeholder is where it isn't allowed, or it names something outside the automation's scope. `detail` is the pointer. |
| `automation.limit_reached` | The scope already has 50 automations. |

`changed` with an event other than `item.updated` is `mutation.args_invalid` at `/trigger/changed`.

## Effects

`run_as_actor_id` is set to the person who applies the mutation. If that person has no Automations agent yet, it is created in the same transaction, which records `actor.created` with the person as actor.

Events: `automation.created` with the automation.

## Concurrency

Creates; ids never conflict.

## Optimistic client effect

Add the automation.
