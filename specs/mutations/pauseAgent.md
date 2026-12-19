# pauseAgent (version 1)

Pause an agent: it keeps its credentials and can still read, but the server rejects every mutation it sends until a person resumes it with [`resumeAgent`](resumeAgent.md).

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `PauseAgentArgs` in `specs/openapi/v1.yaml`.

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

Events: `agent.paused`.

Sets the agent's `paused_at`. From then on every mutation the agent sends, proposals included, is rejected with `agent.paused` (403), and stored like any other rejection. Reads, the event feed and its tokens keep working, so it can wait and resume where it left off. Its open proposals stay open for people to decide. Pausing a paused agent is applied without an event.

Pausing is the quick, reversible stop for an agent doing the wrong thing; [`disableAgent`](disableAgent.md) is the permanent one, which also revokes its credentials and supersedes its proposals.

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

Set the agent's `paused_at` to now.
