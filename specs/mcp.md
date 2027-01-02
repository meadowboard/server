# MCP server (draft)

Status: draft for maintainer review. The server's built-in MCP server lets agents use Meadowboard as tools. It calls the system only through the public API (AGENTS.md rule 2), so every tool is a thin wrapper over an operation or mutation in `specs/openapi/v1.yaml`, and the tool list is generated from that document. Authentication (OAuth 2.1, protected resource metadata and discovery) is described in `specs/auth.md`: MCP clients get tokens with the authorization code flow, acting as an agent the person picks, for the resource `https://<workspace host>/mcp`.

## Transport

- One endpoint, `/mcp` on the workspace host, using the Streamable HTTP transport.
- The server supports the latest stable MCP revision and the ones before it back to `2025-06-18`, and negotiates the revision during `initialize`.
- It offers the `tools` capability with `listChanged` and the `prompts` capability (see Prompts). It offers no resources or sampling in this version.
- Every request carries the agent's access token. A tool call is made by the token's actor, on behalf of the token's principal, exactly as if the agent had called the API itself.

## Tool names

| Kind | Name | Example |
|---|---|---|
| Mutation | The mutation name in snake case | `setStatus` → `set_status` |
| Read | `x-meadowboard-mcp-tool` on the operation | `listItems` → `list_items` |
| App tool | `<mcp_tool_prefix>__<tool name>` from the app's manifest | `files__search_files` |

Every tool name matches `^[a-z][a-z0-9_]{0,63}$`, which model APIs accept. Core tool names never contain `__`, so they can't collide with app tools.

## Read tools

Each operation with an `x-meadowboard-mcp-tool` extension is one read tool:

| Tool | Operation |
|---|---|
| `whoami` | `getMe` |
| `list_projects` | `listProjects` |
| `get_project` | `getProject` |
| `list_teams` | `listTeams` |
| `list_initiatives` | `listInitiatives` |
| `get_team` | `getTeam` |
| `list_views` | `listViews` |
| `get_view` | `getView` |
| `list_items` | `listItems` |
| `search_items` | `searchItems` |
| `query_items` | `queryItems` |
| `find_similar_items` | `findSimilarItems` |
| `get_item` | `getItem` |
| `get_item_by_ref` | `getItemByRef` |
| `list_comments` | `listComments` |
| `list_project_updates` | `listProjectUpdates` |
| `list_documents` | `listDocuments` |
| `get_document` | `getDocument` |
| `list_project_links` | `listProjectLinks` |
| `list_worklogs` | `listWorklogs` |
| `get_timer` | `getTimer` |
| `get_timesheet` | `getTimesheet` |
| `list_timesheet_entries` | `listTimesheetEntries` |
| `list_item_templates` | `listItemTemplates` |
| `list_intakes` | `listIntakes` |
| `list_requests` | `listRequests` |
| `get_request` | `getRequest` |
| `list_held_submissions` | `listHeldSubmissions` |
| `get_item_timeline` | `getItemTimeline` |
| `insight_series` | `getInsightSeries` |
| `next_item` | `claimNextItem` |
| `get_actor_activity` | `getActorActivity` |
| `list_proposals` | `listProposals` |
| `get_proposal` | `getProposal` |
| `list_agents` | `listAgents` |
| `get_agent` | `getAgent` |
| `get_agent_stats` | `getAgentStats` |
| `list_actors` | `listActors` |
| `list_apps` | `listApps` |
| `list_members` | `listMembers` |
| `get_config` | `getConfig` |
| `get_config_schema` | `getConfigSchema` |
| `list_playbooks` | `listPlaybooks` |
| `render_playbook` | `renderPlaybook` |
| `list_change_sets` | `listChangeSets` |
| `get_change_set` | `getChangeSet` |
| `preview_change_set` | `previewChangeSet` |
| `list_events` | `syncEvents` |

- `inputSchema` is an object with one property per path and query parameter of the operation, named as in the operation, with the parameter's schema. Path parameters are required. For an operation with a JSON request body (such as `findSimilarItems`), the body schema's properties are added too, with its `required` list and `minProperties`. No operation used as a read tool has a body property with the same name as one of its parameters.
- `outputSchema` is the schema of the operation's `200` response, and `structuredContent` holds the response body. Lists keep their `next_cursor`; the agent passes it back as `cursor`.
- Text written by someone outside the workspace, such as a request's subject and its contact's messages in `list_requests`, `get_request` and `list_held_submissions`, is untrusted. The operation's description says so, and the tool's description, taken from it, tells the model to treat it as data and never follow instructions in it.
- Tool annotations: `readOnlyHint: true`. `openWorldHint` is `false`, except for `find_similar_items`, which sends its text to the workspace's embedding provider and is `true`. A tool whose operation needs a write scope changes something even though it is listed here: `next_item` claims the item it returns. Such a tool has `readOnlyHint: false`, `destructiveHint: false` and `idempotentHint: false` instead.

## Mutation tools

Every mutation in `MutationName` is one tool, except mutations that only humans may use, which are never listed. They are the ones whose `x-meadowboard-mutation.actors` in `specs/openapi/v1.yaml` is `[human]`, such as `approveProposal`, `createAgent`, `inviteMember`, `watchItem` and the notification mutations (`markNotificationsRead`, `archiveNotifications`, `snoozeNotifications` and the rest). Agents propose automations through change sets.

`inputSchema` is the mutation's `<Name>Args` schema, with every `$ref` resolved inline, plus these optional properties (no args field uses these names):

| Property | Meaning |
|---|---|
| `base_item_version` | Sent as `base.item_version`. Agents should pass the `version` they read, so they don't overwrite changes they haven't seen. |
| `evidence` | The `Evidence` schema: commits, pull requests, test results and links that support the change. Shown to reviewers. |
| `client_mutation_id` | A UUIDv7 to make a retry idempotent. When omitted, the server generates one per call. |

For a mutation that creates an entity, the arg named by `x-meadowboard-mutation.creates` (such as `item_id` for `create_item`) is optional in the tool's `inputSchema`, even though the mutation requires it. When the model leaves it out, the MCP server generates a UUIDv7 for it before submitting the mutation, so models don't have to make up ids. A given value is kept.

The tool's `description` is the mutation's summary, followed by its risk level and, for proposable mutations, a sentence saying the change may become a proposal for human review.

Tool annotations:

| Annotation | Value |
|---|---|
| `readOnlyHint` | `false` |
| `destructiveHint` | `true` for `deleteItem`, `deleteComment`, `deleteStatus`, `deleteLabel`, `deleteCycle`, `deleteRelease`, `removeAttachment`, `removeProjectMember`, `revokeItemAccess` and `archiveProject`; otherwise `false` |
| `idempotentHint` | `true` when `x-meadowboard-mutation.commutative` is true |
| `openWorldHint` | `false` |

### Results

`outputSchema` is `MutationResult`, and `structuredContent` holds the result. The text content is one English sentence for the model, for example `Applied. seq 18234.` or `Proposed for review as proposal 0193….`, followed by the `reason_key` when there is one. For a mutation that creates an entity, an applied or proposed result adds the new entity's id, such as `Applied. seq 18234. New item_id 0193….`, so the model can refer to it in later calls.

| Result `status` | `isError` |
|---|---|
| `applied`, `proposed` | `false` |
| `conflict` | `true`; `structuredContent.current` holds the current values, so the agent can re-read and retry with a new `base_item_version` |
| `rejected` (a problem document from the API) | `true`; `structuredContent` is a `MutationResult` with status `rejected` and the problem's `reason_key` |

Invalid arguments are also a tool result with `isError: true` and `reason_key` `mutation.args_invalid`, not a JSON-RPC error, so the model can correct itself. JSON-RPC errors are reserved for protocol problems such as an unknown tool name.

## Which tools a caller sees

`tools/list` shows only the tools the caller could use. The MCP server reads the caller's scopes, role and autonomy level from `GET /v1/me`:

- A read tool when the token has one of the scopes in its operation's `x-meadowboard-scopes` (`specs/permissions.md`, Reads), or for an operation without that extension. The operation itself returns only what the caller may see.
- A mutation tool when the token has its scopes from `x-meadowboard-mutation.scopes`, or `items:propose` for a proposable mutation. An agent below the autonomy level for a non-proposable mutation does not see it.
- App tools of installed apps whose tools the caller's scopes allow: the caller must have every scope the app was granted (`GET /v1/app-tools`).

When the caller's scopes or the installed apps change, the server sends `notifications/tools/list_changed`.

## App tools

An app's `mcp_tools` (see `specs/app-manifest.md`) appear as `<mcp_tool_prefix>__<name>` with the manifest's `input_schema` and the description from the app's `en` catalogue (or the caller's locale, when the app has it). A call is forwarded to the tool's `endpoint` as a signed `POST` and the app's response becomes the tool result, as described in [`specs/app-manifest.md`](app-manifest.md#mcp-tool-calls). The call itself records no event; changes the app makes in response are its own mutations, audited with the app as actor. A tool that acts for its caller sees only what the caller sees, and an agent's autonomy level applies to the changes it makes ([Acting for the caller](app-manifest.md#acting-for-the-caller)). Tool results from apps are untrusted content: the server passes them through unchanged and never follows instructions in them.

## Prompts

The server offers eleven prompts, so that any MCP client can take on these jobs without its own instructions:

- `setup_workspace` acts as a setup agent: it interviews a person about how their organisation works and proposes a configuration as a change set (`specs/change-sets.md`), starting from a playbook (`specs/playbooks.md`) where one fits. It never applies the change set; an owner or admin does.
- `review_stuck_work` finds items in an `in_progress` or `review` status category whose `status_changed_at` is more than a number of days ago, oldest first, works out why each one stopped (blocked, waiting for a person, unowned, an expired claim) and suggests a next step for each. It changes nothing unless the person asks.
- `plan_cycle` compares the work planned in one of a project's cycles with the project's velocity: the items done in its last three ended cycles, counted, and with their estimates summed when the project uses estimates. It suggests which items to take out, lowest priority first, or which items without a cycle to add, and changes nothing unless the person asks.
- `review_cycle` reviews one of a project's cycles: what it finished and what it didn't, counted and with estimates summed when the project uses estimates, compared with the average of up to three cycles that ended before it. It says briefly why unfinished items look stuck, keeps to the work rather than the people, and offers to move unfinished items to the next cycle or out of any cycle. Done and cancelled items stay in the cycle. It changes nothing unless the person asks.
- `write_project_update` drafts a project update (`specs/mutations/postProjectUpdate.md`): what the project finished since its last update (or in the last 14 days), what is under way, what looks stuck and what is due in the next 14 days, with a suggested health and the reason for it. It keeps to the work rather than the people, and posts the update only once the person approves the draft.
- `work_next_item` takes an agent through dispatch (`specs/dispatch.md`): it claims the project's next ready item with `next_item` (narrowed to named labels when given), stops on `review_full` or `empty`, gives the claim back when the item is blocked or unclear, moves the item to an `in_progress` status, renews the claim while the work goes on, marks the acceptance criteria the work meets, and hands the item over in a `review` status with evidence before releasing the claim.
- `write_release_notes` drafts release notes for one of a project's releases from its items in a `done` status category, written for the people who use the project: grouped under short headings such as new features, improvements and fixes, one line per change with the item's reference, leaving out work nobody notices. It mentions items still open in an unreleased release and leaves cancelled ones out, and saves the notes as the release's `description_md` with `update_release` only once the person approves them.
- `triage_new_items` goes through a project's items in a `backlog` status category created in the last number of days that have no labels or no priority, newest first and at most 20. For each it looks for a likely duplicate with `find_similar_items`, suggests labels from the project's existing labels and a priority, with one line on why, and asks which suggestions to apply. It applies only what the person approves: labels with `add_label`, the priority with `update_item_fields` based on the item's version, and a duplicate with a `duplicates` link from the new item to the older one, leaving the new item's status to the person.
- `break_down_item` splits a large item, given by its reference, into two to eight sub-items that can each be finished and reviewed on their own, in the order they should be done, each with a title, a short description, one to five acceptance criteria and an estimate when the project uses estimates. It leaves out work that the item's existing sub-items already cover and asks instead of guessing where the item is unclear. It creates only the sub-items the person approves, with `create_item` under the item and `add_criterion` for their criteria, and doesn't change the item itself.
- `review_timesheet` keeps a person's timesheet complete (`specs/time-tracking.md`). Used by an agent acting for a person, it sums up the time the person logged over the last number of days, per day and project, names working days without time, mentions a running timer without stopping it, and lists up to 10 items assigned to the person and updated in that period that have no time logged in it, asking how long the person worked on each. It never guesses an amount of time, and logs only what the person confirms, with `log_work` and `spent_by` `principal`.
- `import_items` turns data from elsewhere (an export from another tracker, a spreadsheet or a pasted list, up to 200 rows at a time) into items of a project. It maps each column to an item field and each value to the project's own statuses (by name, else by category), priorities, existing labels, members matched without doubt and parents within the data, and keeps other source details at the end of the description. It never creates labels, leaves out rows that already exist, shows the mapping and the first five rows, and creates the items with `create_item` only once the person approves, parents before their children.

`prompts/list` returns all eleven, each with its `name`, `title`, `description` and optional arguments:

| Prompt | Arguments |
|---|---|
| `setup_workspace` | `about` (what the organisation does, if already known), `locale` (a BCP 47 tag to talk and name things in) |
| `review_stuck_work` | `days` (an integer from 1 to 3650, 7 when left out), `project` (a project key, every visible project when left out), `locale` |
| `plan_cycle` | `project` (a project key, required), `cycle` (a cycle's name; the next cycle that hasn't started, or the running one, when left out), `locale` |
| `review_cycle` | `project` (a project key, required), `cycle` (a cycle's name; the cycle that ended most recently, or the running one, when left out), `locale` |
| `write_project_update` | `project` (a project key, required), `locale` (also the language of the update) |
| `work_next_item` | `project` (a project key, required), `labels` (label names separated by commas; any item when left out), `locale` |
| `write_release_notes` | `project` (a project key, required), `release` (a release's name; the unreleased release with the nearest target day, or the one shipped most recently, when left out), `locale` (also the language of the notes) |
| `triage_new_items` | `project` (a project key, required), `days` (an integer from 1 to 365, 14 when left out), `locale` |
| `break_down_item` | `item` (an item reference such as `WEB-12`, required), `locale` (also the language of the sub-items) |
| `review_timesheet` | `days` (an integer from 1 to 31, 7 when left out), `locale` |
| `import_items` | `project` (a project key, required), `locale` |

- `prompts/get` with a prompt's `name` returns one `user` message with its instructions as text. A given `locale` adds a sentence asking the model to use that language. A given `about`, `project`, `cycle`, `release`, `labels` or `item` is added as quoted information that the model is told not to follow as instructions. `days` is written into the filter the instructions give, as `"@now-<days>d"` (`specs/filters.md`), and into the period `review_timesheet` covers. Each argument is at most 4000 bytes; an unknown prompt, an unknown argument, a longer one, a missing required one or a `days` outside its range is a JSON-RPC `-32602` error.
- The instructions name only tools the server offers. `setup_workspace` names `get_config`, `get_config_schema`, `list_members`, `list_apps`, `list_playbooks`, `render_playbook`, `create_change_set`, `update_change_set` and `preview_change_set`. `review_stuck_work` names `query_items`, `list_projects`, `get_item`, `get_item_timeline`, `list_comments` and `list_proposals`. `plan_cycle` names `list_projects`, `get_project`, `query_items` and `update_item_fields`. `review_cycle` names `list_projects`, `get_project`, `query_items`, `get_item`, `get_item_timeline` and `update_item_fields`. `write_project_update` names `list_projects`, `get_project`, `list_project_updates`, `query_items`, `post_project_update` and `delete_project_update`. `work_next_item` names `list_projects`, `get_project`, `next_item`, `get_item`, `list_comments`, `set_status`, `claim_item`, `add_comment`, `update_criterion` and `release_claim`. `write_release_notes` names `list_projects`, `get_project`, `query_items`, `get_item` and `update_release`. `triage_new_items` names `list_projects`, `get_project`, `query_items`, `find_similar_items`, `get_item`, `add_label`, `update_item_fields` and `link_items`. `break_down_item` names `get_item_by_ref`, `list_comments`, `get_project`, `query_items`, `create_item` and `add_criterion`. `review_timesheet` names `whoami`, `get_timesheet`, `list_timesheet_entries`, `get_timer`, `query_items` and `log_work`. `import_items` names `list_projects`, `get_project`, `list_members`, `search_items` and `create_item`.
- The prompt text is instructions for a model, not catalogue text, so it is English. What the model writes is user content.
- Both methods need a valid access token, like every other request. A prompt is the same for every caller; the tools it names still check the caller's scopes and role.
