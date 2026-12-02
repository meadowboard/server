# createProposal (version 1)

Propose a mutation for human review instead of applying it.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateProposalArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `proposal_id` | string (uuid) | yes | Id of the new proposal, a client-generated UUIDv7. |
| `mutation` | ProposedMutation | yes |  |
| `rationale_md` | string | no | Why the change is proposed, for the reviewer. (at most 20000 characters) |

## Permissions

Scopes: `items:propose`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `mutation.unknown` | The proposed mutation name is unknown, or is itself a proposal mutation. |
| `mutation.args_invalid` | The proposed args do not match the named mutation's args schema. |
| `item.not_found` | The target item does not exist or the actor cannot see it. |
| `project.not_found` | The project of a proposed `createItem` does not exist or the actor cannot see it. |

## Effects

Events: `proposal.created`.

`items:write` also allows proposing. Evidence (commits, pull requests, test results) goes in the envelope's `evidence`. The server also creates a proposal by itself when an agent or app without enough autonomy submits a mutation directly; the result is then `proposed`. Proposal mutations cannot be proposed.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the proposal with status `open`. The proposed change is **not** applied locally.
