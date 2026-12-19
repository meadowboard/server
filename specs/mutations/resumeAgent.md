# resumeAgent (version 1)

Let a paused agent work again.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ResumeAgentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `agent_id` | string (uuid) | yes | The agent's actor id. |

## Permissions

Scopes: none; only humans signed in with a session may use it. A token acting on behalf of a human is rejected with `permission.denied`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans may manage agents: agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `agent.not_found` | The agent does not exist. |
| `agent.not_allowed` | The caller is neither the agent's owner nor an admin. |

## Effects

Events: `agent.resumed`.

Clears the agent's `paused_at`, so its mutations are accepted again (see [`pauseAgent`](pauseAgent.md)). Mutations rejected while it was paused stay rejected; the agent sends them again with new `client_mutation_id`s. Resuming an agent that is not paused is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the agent's `paused_at` to null.
