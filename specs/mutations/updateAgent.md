# updateAgent (version 1)

Change an agent's name, description, owner, autonomy or scopes.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `UpdateAgentArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `agent_id` | string (uuid) | yes | The agent's actor id. |
| `fields` | object | yes | Only the fields to change. |
| `fields.display_name` | string | no | (1–100 characters) |
| `fields.description` | string | no | (at most 2000 characters) |
| `fields.owner_actor_id` | string (uuid) | no | The new owner, an active human member. |
| `fields.autonomy_level` | `propose` \| `auto_low_risk` \| `auto` | no | `propose`: every change becomes a proposal. `auto_low_risk`: low-risk mutations apply directly, the rest become proposals. `auto`: everything the scopes allow applies directly. |
| `fields.granted_scopes` | array of OAuthScope | no | The most the agent's tokens may carry. |
| `fields.model_hint` | string \| null | no | (at most 200 characters) |

## Permissions

Scopes: none; only humans signed in with a session may use it. A token acting on behalf of a human is rejected with `permission.denied`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

This mutation cannot be proposed. Only humans may manage agents: agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `agent.not_found` | The agent does not exist. |
| `agent.not_allowed` | The caller is neither the agent's owner nor an admin. |
| `agent.owner_not_human` | The new owner is not an active human member. |
| `agent.builtin` | The agent is built in, such as a person's setup assistant. Only `disableAgent` and `enableAgent` apply to it. |
| `agent.grant_not_allowed` | A member tried to set autonomy `auto`, grant `confidential:read`, hand the agent to another owner, or add a scope to an agent that has autonomy `auto` or `confidential:read`. |

## Effects

Events: `agent.updated`, `token.revoked`.

The agent's owner or an admin may update it, with the same limits as `createAgent`. An admin's grant of `auto` or `confidential:read` covers the scopes the admin chose: a member may remove scopes from such an agent or lower its autonomy, but may add a scope only once the agent has neither. Removing a scope revokes every token of the agent that carries it, and changing the owner revokes every token of the agent, because tokens act on the owner's behalf (`token.revoked` for each). The agent gets a new token from the token endpoint.

## Concurrency

Last writer wins. `base` is ignored.

## Optimistic client effect

Set the given fields.
