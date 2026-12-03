# createAgent (version 1)

Register an agent.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateAgentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `agent_id` | string (uuid) | yes | Actor id of the new agent, a client-generated UUIDv7. |
| `display_name` | string | yes | (1–100 characters) |
| `description` | string | no | (at most 2000 characters) |
| `owner_actor_id` | string (uuid) | no | The human responsible for the agent; its tokens act on this human's behalf. Default: the caller. |
| `autonomy_level` | `propose` \| `auto_low_risk` \| `auto` | no | `propose`: every change becomes a proposal. `auto_low_risk`: low-risk mutations apply directly, the rest become proposals. `auto`: everything the scopes allow applies directly. (default `propose`) |
| `granted_scopes` | array of OAuthScope | yes | The most the agent's tokens may carry. |
| `model_hint` | string | no | Free text, e.g. the model the agent runs on. Informational. (at most 200 characters) |

## Permissions

Scopes: none; only humans signed in with a session may use it. A token acting on behalf of a human is rejected with `permission.denied`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans may manage agents: agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `agent.owner_not_human` | The owner is not an active human member. |
| `agent.grant_not_allowed` | A member tried to set autonomy `auto`, grant `confidential:read`, or name another owner. |

## Effects

Events: `actor.created`.

Any member (not a guest) may register an agent they own, with autonomy `propose` or `auto_low_risk` and any scopes except `confidential:read`. Owners and admins may also set `auto`, grant `confidential:read` and name another owner. The agent has no credentials yet: create them with `POST /v1/agents/{agentId}/client-secret`.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the agent actor.
