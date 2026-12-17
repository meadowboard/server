# reopenProposal (version 1)

Take back a rejection: a rejected proposal waits for review again.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ReopenProposalArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `proposal_id` | string (uuid) | yes | The proposal. |

## Permissions

Scopes: `items:write`. Only the human who rejected the proposal may reopen it. The actor must also be allowed to see the proposal; one it may not see is reported as not found.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `proposal.not_found` | The proposal does not exist or the actor cannot see it. |
| `proposal.reviewer_not_human` | The actor is not a human. |
| `proposal.not_rejected` | The proposal is not `rejected`. |
| `proposal.not_reviewer` | The actor is not the person who rejected it. |
| `proposal.replaced` | Another proposal of the same mutation on the same item, by the same proposer acting for the same principal, is `open`. Reopening would put two versions of one change in front of the reviewer, which [superseding](createProposal.md#superseding) prevents for open proposals. |

## Effects

Events: `proposal.reopened`.

The proposal becomes `open` again and its review is cleared: `reviewed_by`, `reviewed_at` and the rejection's reason. It is reviewed like any open proposal: approving it runs every check of `approveProposal`, including the three-way check against the item version it was proposed on. Reopening sends no notification; the proposer was told about the rejection, and is told about the next decision.

This is what a reviewer's Undo after rejecting does. An approval cannot be taken back this way: its change has been applied, and is undone like any other change.

## Concurrency

Rejecting and reopening are serialised on the proposal row. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Set the proposal to `open`.
