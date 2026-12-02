# rejectProposal (version 1)

Reject an open proposal.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `RejectProposalArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `proposal_id` | string (uuid) | yes | The proposal. |
| `reason_md` | string | no | Why it was rejected, for the proposer. (at most 20000 characters) |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every item the args name; an item it may not see is reported as not found.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `proposal.not_found` | The proposal does not exist or the actor cannot see it. |
| `proposal.not_open` | The proposal is not `open`. |
| `proposal.reviewer_not_human` | Only human actors may reject. |

## Effects

Events: `proposal.rejected`.

Only humans may reject. A proposer may withdraw its own open proposal by rejecting it.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Set the proposal to `rejected`.
