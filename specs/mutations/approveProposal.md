# approveProposal (version 1)

Approve an open proposal and apply its mutation.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `ApproveProposalArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `proposal_id` | string (uuid) | yes | The proposal. |
| `note_md` | string | no | Optional note to the proposer. (at most 20000 characters) |
| `args` | object | no | The proposed mutation's args as the reviewer edited them, applied instead of the proposed ones. |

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
| `proposal.proposer_not_allowed` | The proposer may no longer make this change (see Effects). The proposal stays `open`, so the reviewer can reject it. |
| `proposal.edit_target_changed` | The edited `args` name another project or item than the proposal. |
| `mutation.args_invalid` | The edited `args` are not valid args of the proposed mutation (detail `/args/...`). |

## Effects

Events: `proposal.approved`, `proposal.conflict`, plus the events of the proposed mutation.

Only humans may approve, and never their own proposal. The proposed mutation is applied with the proposer as `actor`, the proposer's `on_behalf_of`, and the approver recorded as `reviewed_by`. Permissions are checked again for the proposer at this moment:

- The proposer, and the actor it acted for, must still be active, and a human it acted for must still be a member of the workspace.
- The proposer needs every scope the proposed mutation needs. `items:propose` stands in for `items:write`, `comments:write` and `attachments:write`, so an agent that may only propose can still have its proposals approved; other scopes, such as `confidential:read` for `setConfidential`, it needs itself.
- Autonomy levels do not apply: the approval is the human decision they ask for.
- Every other permission check of the proposed mutation runs as the proposer. One that fails with `403` is reported as `proposal.proposer_not_allowed`. An entity the proposer can no longer see is reported as not found, as for any mutation.

### Edit and approve

With `args`, the reviewer approves an edited version of the proposal: the edited args are applied instead of the proposed ones, with the same mutation name and version. They are validated like proposed args, and must name the same project and item as the proposal. Everything else is as for an unedited approval: the mutation is applied as the proposer, with every permission check above, and the approver is `reviewed_by`. `proposal.approved` carries the applied args as `edited_args`, so the audit log shows what the reviewer changed. The stored proposal keeps the args as proposed.

If a check fails, nothing changes and the proposal stays `open`. The events of the proposed mutation follow `proposal.approved` in the same transaction, and their `mutation` field names `approveProposal` with the approval's `client_mutation_id`, so the approver's client confirms its optimistic entry from them.

## Concurrency

The proposed mutation runs its own three-way check against the `base` stored with the proposal. If it conflicts, the proposal becomes `conflict` (`proposal.conflict`) and the result is `conflict`.

## Optimistic client effect

Set the proposal to `approved` and apply the proposed mutation's own optimistic effect, with the edited `args` when given.
