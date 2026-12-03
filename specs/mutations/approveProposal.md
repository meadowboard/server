# approveProposal (version 1)

Approve an open proposal and apply its mutation.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ApproveProposalArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `proposal_id` | string (uuid) | yes | The proposal. |
| `note_md` | string | no | Optional note to the proposer. (at most 20000 characters) |

## Permissions

Scopes: `items:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `proposal.not_found` | The proposal does not exist or the actor cannot see it. |
| `proposal.not_open` | The proposal is not `open`. |
| `proposal.self_review` | The actor created the proposal, or the proposal was made on the actor's behalf. |
| `proposal.reviewer_not_human` | Only human actors may approve. |

## Effects

Events: `proposal.approved`, `proposal.conflict`, plus the events of the proposed mutation.

Only humans may approve, and never their own proposal. The proposed mutation is applied with the proposer as `actor`, the proposer's `on_behalf_of`, and the approver recorded as `reviewed_by`. Permissions are checked again for the proposer at this moment. The events of the proposed mutation follow `proposal.approved` in the same transaction, and their `mutation` field names `approveProposal` with the approval's `client_mutation_id`, so the approver's client confirms its optimistic entry from them.

## Concurrency

The proposed mutation runs its own three-way check against the `base` stored with the proposal. If it conflicts, the proposal becomes `conflict` (`proposal.conflict`) and the result is `conflict`.

## Optimistic client effect

Set the proposal to `approved` and apply the proposed mutation's own optimistic effect.
