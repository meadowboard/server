# Views

Status: draft for maintainer review.

A view is a saved way of looking at items: a filter, a grouping, an order, the properties to show and a layout. Boards, backlogs, sprint boards and roadmaps are all views; there is no separate board or backlog object. The schema is `View` in `openapi/v1.yaml`.

## What a view holds

| Field | Meaning |
|---|---|
| `name` | 1–100 characters. |
| `description` | What the view is for, such as "Bugs to fix before the release", in plain text: at most 500 characters, with surrounding whitespace trimmed. Empty when not described. |
| `scope` | Where the view lives: `{"kind": "workspace"}`, `{"kind": "team", "id": …}` or `{"kind": "project", "id": …}`. It never changes. |
| `shared` | A shared view is visible to everyone who can see its scope. A personal view is visible only to its owner. |
| `owner_actor_id` | The person who created it (the principal, when an agent or app created it for someone). |
| `layout` | `list`, `board`, `table`, `timeline` or `calendar`. |
| `filter` | An item filter ([`filters.md`](filters.md)). Relative values such as `@me` and `@today` are stored as they are and resolved each time the view is shown. |
| `group_by`, `sub_group_by` | A field to group by (columns on a board, sections in a list), and a second one (swimlanes on a board). `sub_group_by` needs `group_by` and differs from it. Items with several labels appear under each label. |
| `order_by` | An order ([`filters.md`](filters.md#order)) within each group. |
| `properties` | The item properties the view shows, in order, at most 20. |

## Custom fields

`group_by`, `sub_group_by`, `properties` and the field of `order_by` ([`filters.md`](filters.md#ordering-by-a-custom-field)) also take `field:<key>`, a custom field defined in the workspace ([`fields.md`](fields.md)), checked only for the form of the key, since a view can outlive a field or apply to projects with different fields. The field that applies to an item is the one with the key among the workspace-wide fields and those of the item's project.

- Grouping by a `select` field gives one group per option, in option order, then one for items without a value. A `multi_select` field groups like labels: an item appears under each of its options. An `actor` field gives one group per actor, as `assignee` does.
- Grouping by a field of another type, by an archived field or by a key no field has shows the items as if `group_by` were not set (or `sub_group_by`, when that is the one).
- As a property, the field shows its value; an archived field or a key no field has shows nothing.

## Which items a view shows

The items a view shows are those its filter matches, among the items the person looking may see. A team or project scope adds a condition: the view shows the items that match both

```json
{ "all": [ { "field": "project", "op": "in", "value": ["<project id>"] }, <the view's filter> ] }
```

(`team` for a team scope). Clients evaluate views on their local copy with the same rules, and the server does with `POST /v1/items/query`, so a view looks the same online and offline.

## Who sees and changes views

| | Personal view | Shared view |
|---|---|---|
| Sees it | its owner | everyone who can see the scope: a project's viewers, a team's viewers (everyone but guests outside the team), or everyone in the workspace |
| Changes or deletes it | its owner | everyone who sees it, except guests |

Guests can save personal views only. Making a personal view shared, or a shared view personal, is a change like any other. Deleting a team deletes its views.

## Built-in views

Clients offer a few views that are not stored, so every project and person has them from the start. They are defined here so that every client offers the same ones:

| Where | Name | Filter | Layout and grouping |
|---|---|---|---|
| Project | All | `{"all": []}` | list |
| Project | Active | `status_category` in `todo`, `in_progress`, `review` | list, grouped by status |
| Project | Backlog | `status_category` in `backlog`, `todo`; with cycles on, also `cycle` in `null` or one of the project's open cycles | list in rank order; with cycles on, grouped by cycle (see below) |
| Project (cycles on) | Current cycle | the project's current cycle | board, grouped by status |
| My work | Assigned | `assignee` in `@me`, `status_category` not in `done`, `cancelled` | list, grouped by project |
| My work | Created | `created_by` in `@me` | list, ordered by `created_at` descending |
| Workspace | Roadmap | `parent` in `null` and `due_on` set | timeline, grouped by project |

A built-in view can be saved as a new view to change it.

## Calendar

The `calendar` layout places each item on its due day (`due_on`) in a month grid, so that work due on the same day reads together. An item without a due day is left out of the grid; clients say how many the filter matched without one, so nothing seems lost. An item that repeats ([`setItemRecurrence`](mutations/setItemRecurrence.md)) appears once, on the due day of its open occurrence; clients don't project future occurrences, because the server creates each one only when the one before it closes. Grouping doesn't change the grid; `order_by` orders the items within a day. Moving an item to another day sets `due_on` with `updateItemFields`.

The Backlog is where work is planned. With cycles on, it shows one section per open cycle (the current one and those after it: every cycle that ends today or later), in date order and also when empty, and a last section for items without a cycle. Moving an item between sections sets or clears its cycle with `updateItemFields` (`cycle_id`), and ordering within a section uses `moveItem`. "Open" is evaluated by the client from the project's cycles, so the filter it evaluates lists those cycles' ids; a Backlog saved as a new view keeps the ids it had when saved.


## Reading and changing

`GET /v1/views` lists the views the caller can see, optionally for one scope; `GET /v1/views/{viewId}` returns one (MCP `list_views`, `get_view`). The mutations are [`createView`](mutations/createView.md), [`updateView`](mutations/updateView.md) and [`deleteView`](mutations/deleteView.md). Their events, `view.created`, `view.updated` and `view.deleted`, reach a personal view's owner only, and a shared view's events reach whoever can see its scope (see [`events.md`](events.md)). When a view stops being shared, the event that says so still reaches everyone who saw it, so their clients drop it.
