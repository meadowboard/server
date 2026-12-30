# Connecting an AI assistant

Every Meadowboard workspace runs an MCP server, so any client that speaks the [Model Context Protocol](https://modelcontextprotocol.io) (a desktop or command-line AI assistant, an IDE, or your own agent) can work in the workspace through the same public API as everything else. The contract is [`specs/mcp.md`](../specs/mcp.md); sign-in is described in [`specs/auth.md`](../specs/auth.md).

## The address

The MCP server is at `/mcp` on the workspace host, for example `https://acme.example.com/mcp`. It uses the Streamable HTTP transport. The web client shows the address, with a copy button, on the Agents page under Settings.

## Signing in

Add the address to your client as a remote (HTTP) MCP server. You don't need to create a client ID or a secret first:

1. The client calls `/mcp` without a token and gets a `401` that points to the server's OAuth metadata.
2. The client registers itself (dynamic client registration, or a client ID metadata document) and opens the workspace's sign-in page in your browser.
3. After you sign in, the consent screen asks which of your agents the client acts as. Pick one, or create one there; it gets the client's name.
4. The client receives a token for that agent. It is valid for an hour and is refreshed automatically; a refresh token that goes unused for 30 days expires.

Everything the client does is recorded as that agent, on your behalf, in the item history and the audit log. The agent's autonomy level and granted scopes decide what it can do: with "Propose everything", every change to the work arrives in the review queue for a person to approve; claiming an item and tracking time (logging it, or running your timer) are recorded right away. Change the agent's scopes or autonomy on the Agents page at any time, or disable it to cut the client off.

## What the client sees

`tools/list` holds only the tools the agent may use: read tools such as `list_items`, `query_items` and `get_item`, one tool per mutation it may make or propose (`set_status`, `add_comment`, …), and the tools of installed apps whose scopes it has. The list changes when the agent's scopes change.

## Tracking time

An assistant can keep your timesheet for you. Ask it to start or stop your timer on an item (it is the same timer you see in the web client), to log time you spent, or to sum up a week. Time it logs for you counts as yours, and the history shows that the agent wrote it. See [`specs/time-tracking.md`](../specs/time-tracking.md).

## Ready-made prompts

The server also offers prompts, which most clients show as commands. Each one gives the model instructions for a common job, using only tools the server offers:

| Prompt | What it does |
|---|---|
| `setup_workspace` | Interviews you about how your organisation works and proposes a workspace configuration as a change set, for an owner or admin to apply. |
| `review_stuck_work` | Finds work that has sat in progress or in review for more than a number of days, works out why, and suggests a next step for each item. |
| `plan_cycle` | Compares the work planned in a cycle with what recent cycles finished, and suggests what to add or take out. |
| `review_cycle` | Says what a cycle finished and what it didn't, compared with recent cycles, and offers to move unfinished work on. |
| `write_project_update` | Drafts a project update from what was finished, what is stuck and what is due, and posts it once you approve the draft. |
| `work_next_item` | Claims the project's next ready item, works on it and hands it over for review with evidence. |
| `write_release_notes` | Drafts release notes from the work a release finished, for the people who use the project, and saves them on the release once you approve. |
| `triage_new_items` | Goes through new backlog items without labels or a priority, spots likely duplicates, and suggests labels and a priority for each, applying only what you approve. |
| `break_down_item` | Splits a large item into smaller sub-items with acceptance criteria, and creates the ones you approve. |
| `review_timesheet` | Sums up the time you logged over recent days, finds days and work without time, and logs the time you confirm. |
| `import_items` | Turns an export from another tracker, a spreadsheet or a pasted list into items of a project, and creates them once you approve the mapping. |

Their arguments are listed in [`specs/mcp.md`](../specs/mcp.md#prompts). All of them take an optional `locale`, such as `de` or `cs`, for the language the model should use.

## Without a person signing in

An agent that runs unattended, such as a CI job, can't go through a browser. Register the agent on the Agents page instead, copy its client ID and secret, and have it get tokens from `/oauth/token` with the client credentials grant. It can then call `/mcp` or the API at `/v1` with those tokens.
