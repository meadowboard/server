# erasePerson (version 1)

Erase the personal data of someone who left the workspace.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ErasePersonArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `actor_id` | string (uuid) | yes | The person's human actor. |

## Permissions

Scopes: none; only humans signed in with a session may use it, and only workspace owners and admins. Anyone else is rejected with `permission.denied`.

Risk: **high**. This mutation cannot be proposed, and agents and apps are rejected with `permission.denied`.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `actor.not_found` | The actor does not exist or is not a human. |
| `member.still_member` | The person is still a member. Remove them first with [`removeMember`](removeMember.md). |
| `erasure.held` | The person did something in a project with an [erasure hold](setErasureHold.md). |

## Effects

Events: `actor.erased`, with the actor as it is afterwards.

Erases what [`../erasure.md`](../erasure.md) lists under "Erasing a person": their name and email address, their account unless another workspace needs it, and what only they could see. What they wrote stays. This can't be undone. Erasing again is applied without an event.

The account lives in the control plane, so it is changed right after the workspace, like a membership (`../members.md`, Where the data lives).

## Concurrency

Commutative: applied regardless of `base`, never returns `conflict`.

## Optimistic client effect

None. When `actor.erased` arrives, a client replaces the actor it holds with the one in the event.
