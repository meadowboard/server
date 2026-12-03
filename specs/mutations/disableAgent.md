# disableAgent (version 1)

Disable an agent and revoke its credentials.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `DisableAgentArgs` in `specs/openapi/v1.yaml`.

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

Events: `actor.disabled`, `token.revoked`, `proposal.superseded`.

Revokes every token and OAuth client of the agent at once. Its past changes, comments and proposals stay; its open proposals become `superseded`, each with a `proposal.superseded` event whose `superseded_by_proposal_id` is null. Disabling a disabled agent is applied without an event.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the agent's status to `disabled`.
