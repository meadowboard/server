# Setup playbooks (draft)

Status: draft for maintainer review.

A playbook sets up a workspace, or part of one, for a kind of work: it asks a few questions and turns the answers into configuration steps, which the caller saves as a change set ([`change-sets.md`](change-sets.md)) for an owner or admin to preview and apply. Playbooks need no language model, so self-hosted servers without one still get a complete setup wizard, and an agent setting up a workspace uses the same playbooks through MCP.

## Reading and rendering

- `GET /v1/playbooks` (`listPlaybooks`, MCP `list_playbooks`, scope `projects:read`) lists the playbooks with their questions, in the caller's language (`PlaybookSummary`).
- `POST /v1/playbooks/{playbookId}/render` (`renderPlaybook`, MCP `render_playbook`, scope `projects:read`) takes `{"answers": {…}}` and returns `RenderedPlaybook`: a `title` and the `steps`, ready for `createChangeSet`, which can record the playbook and answers as the change set's `source` (`specs/change-sets.md`, Source). It writes nothing. The caller may adjust the steps before saving them, for example to rename a status. An unknown playbook is `playbook.not_found` (404); an answer that doesn't fit its question, a missing required answer or an answer to a question the playbook doesn't ask is `playbook.answers_invalid` (400) with `detail` set to the answer's JSON pointer, such as `/answers/project_key`.

Names a playbook creates are rendered in the workspace's default language (`specs/config.md`, Settings) and stored as ordinary names, so they don't change with the reader's language.

## Format

The server embeds its playbooks; each is validated against the `Playbook` schema in `openapi/v1.yaml` when the server starts. Text is given as message keys in `locales/`, translated like every other message. Playbooks the server ships have ids `core.<name>`; ids of other origins are reserved for later.

```json
{ "playbook_version": 1, "id": "core.software_team", "version": "1.0.0",
  "name_key": "playbook.software_team.name", "description_key": "…",
  "questions": [ { "id": "project_key", "type": "text", "label_key": "…", "required": true, "pattern": "^[A-Z][A-Z0-9]{1,9}$" },
                 { "id": "use_cycles", "type": "boolean", "label_key": "…", "required": true, "default": true },
                 { "id": "areas", "type": "text_list", "label_key": "…", "required": false } ],
  "recommended_apps": [],
  "steps": [ { "mutation": "createProject", "version": 1, "args": { "project_id": {"$new": "project"}, "key": {"$answer": "project_key"}, "name": "…" } },
             { "when": {"answer": "use_cycles", "equals": true}, "mutation": "…", "version": 1, "args": {} },
             { "for_each": "areas", "mutation": "createLabel", "version": 1,
               "args": { "label_id": {"$new": "area"}, "project_id": {"$new": "project"}, "name": {"$answer": "item"}, "color": "gray" } } ] }
```

### Questions

| Type | Answer |
|---|---|
| `text` | A string of 1–100 characters after trimming, matching `pattern` when the question has one. |
| `text_list` | Up to 20 strings of 1–50 characters, without repeats (ignoring case). |
| `boolean` | `true` or `false`. |
| `choice` | The `id` of one of the question's `options`. |

A question left out, or answered with `null`, takes its `default`. Without a default, a `required` question must be answered, and an optional one stays unanswered.

### Steps

Each step is one configuration mutation. The language is deliberately small:

- `when` makes a step depend on one answer: `{"answer": id, "equals": value}` or `{"answer": id, "not_equals": value}`. An unanswered question compares as `null`.
- `for_each` names a `text_list` question; the step is made once per entry, in order, and none for an empty list.
- In `args`, `{"$answer": id}` is the answer (`{"$answer": "item"}` the current entry of `for_each`), `{"$t": key}` the message in the workspace's default language, and `{"$new": alias}` an id `createChangeSet` chooses. The same alias is the same id in every step. In a `for_each` step, an alias that no other step uses gets the entry's index (`area:0`, `area:1`, …), so every entry creates its own entity.

Nothing else is evaluated. Rendering a playbook never fails on args; the change set reports any step that doesn't fit its mutation.

## Playbooks

| Id | For |
|---|---|
| `core.software_team` | A team building software: a project (method `scrum` with cycles, `kanban` without) with a board, an "In review" status (category `review`) after "In progress", bug and feature labels, a label per product area, a first release, optional cycles and an optional severity field with an "Open bugs" view grouped by it. |
| `core.agency` | One client of an agency or studio: a `kanban` project named after the client with a board, a "Client review" status after "In progress", a label per service, optional billable (checkbox) and budget (number) fields, and a "Waiting for client" view. |
| `core.support_desk` | Answering customer requests: a `kanban` project with "Waiting on us" and "Waiting on customer" statuses, a label per channel, an optional customer field, "Unassigned", "Waiting on customer" and board views, and, unless turned off, an automation that moves a request waiting on the customer back to "Waiting on us" when anyone but its assignee comments. |
