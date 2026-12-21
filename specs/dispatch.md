# Dispatch (draft)

Status: draft for maintainer review.

Dispatch hands agents, and people who work the same way, their next item. It is how a `relay` project runs (`specs/data-model.md`, methods), but it works in a project of any method.

## Next item

`POST /v1/projects/{projectId}/next-item` (`claimNextItem`, MCP `next_item`, scope `items:write`) claims the best item the caller may take next and returns it as `NextItem`. The body is optional: `label_ids` narrows it to items with at least one of those labels, for example the areas an agent is suited for, and `lease_minutes` sets the claim's lease (as for `claimItem`).

The best item is the first, in rank order, that:

- the caller can see,
- is ready: its status is of the `todo` category,
- is not archived,
- is unassigned or assigned to the caller,
- has no claim, or the caller's own, or one that has lapsed,
- has one of `label_ids`, when given.

The server claims it by submitting `claimItem` as the caller, so the claim is recorded and synced like any other. If another actor claims the item first, the server tries the next one. It does not change the item's status or assignee: the agent moves the item along with the usual mutations once it starts.

## Review limit

Work that nobody can review only piles up. While any status of the `review` category in the project holds at least its `wip_limit` of items that are not archived, dispatch claims nothing and answers with `reason` `review_full`. The agent should then wait, or help with something else, until people have reviewed. Statuses without a limit never stop dispatch.

## Answers

| `item` | `reason` | When |
|---|---|---|
| the claimed item | null | An item was claimed. |
| null | `review_full` | A review status of the project is at its limit. |
| null | `empty` | No item fits. |

An unknown or invisible project is `project.not_found` (404), an archived one `project.archived` (400), and more than 20 `label_ids` or a malformed one `problem.bad_request` (400) with `detail` `/label_ids`.
