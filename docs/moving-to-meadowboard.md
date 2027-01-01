# Moving work into Meadowboard

There are four ways to bring work over from another tool. Which one fits depends on who does it and where the work should land.

| Way | Who | Where the work lands |
|---|---|---|
| [Import a file](#import-a-file) in the web client | Owners and admins | New projects, with history where the source has it |
| [Add items from a CSV file](#add-items-from-a-csv-file) in a project's settings | Anyone who can create items in the project | An existing project |
| [Ask an AI assistant](#ask-an-ai-assistant) | Anyone whose agent may create items | An existing project, one item at a time |
| [Run an SDK example](#run-an-sdk-example) | Anyone with a token that may create items | An existing project, one item at a time |

Issues that should stay on GitHub or Forgejo don't need to be moved: the GitHub and Forgejo apps keep items and issues in sync in both directions.

## Import a file

Under Settings, **Export and import** reads these files:

| Source | File | What it becomes |
|---|---|---|
| Meadowboard | An export (`.json`) | Everything in it, with its history. Use this to move between workspaces or servers. |
| Linear | Issues exported as CSV | One project per team, with the team's key, so `ENG-12` stays item 12 of ENG. Linear projects become labels and project milestones become releases. Linear's export has no comments. |
| Jira | An issue search exported as CSV with all fields | One project per Jira project. Components, and issue types other than tasks and stories, become labels; the first fix version becomes the release. Sprints are left out, because Jira's export has no sprint dates. |
| Trello | A board exported as JSON | One project. Lists become statuses, checklists are added to the descriptions, and closed cards are archived. |
| Asana | A project exported as JSON | One project. Sections become statuses, subtasks become child items and tags become labels. Asana's export has no comments. |
| A spreadsheet, ClickUp, Notion, monday.com or anything else that writes CSV | A CSV file with a title column | One project named after the file. |

The file is read in the browser, then checked by the server before anything is written. You can change each new project's key first, for example when a key is already taken. People named in the file are matched to members by name or email. Anyone who isn't a member stays a name on their work, without access.

### Columns of a CSV file

Only the title is required. Column names are matched without regard to case, and other columns are left out.

| Field | Column names |
|---|---|
| Title | Title, Name, Summary, Task, Task name, Subject |
| Description | Description, Notes, Details, Body, Task content, Content |
| Status | Status, State, Stage, Column, List, Section. Statuses are created in the order they first appear, and their category (backlog, to do, in progress, review, done, cancelled) is guessed from the name. |
| Priority | Priority: 0–4, or a word such as Urgent, High, Medium, Normal, Low, or P0–P3 |
| Labels | Labels, Label, Tags, Tag, separated by commas or semicolons |
| Assignee | Assignee, Assignees, Assigned to, Owner, Person: a name or email, the first one when the cell lists several |
| Dates | Due, Due date, Due on, Deadline; Start, Start date |
| Estimate | Estimate, Points, Story points |
| Times | Created, Created at, Created date, Date created, Created time; Updated, Updated at, Date updated, Last edited time |

The same import is available through the API as `POST /v1/imports`, described in [`specs/export.md`](../specs/export.md#importing). It takes only Meadowboard export documents. The web client turns the other formats into one before uploading.

## Add items from a CSV file

Under a project's settings, **Import items** adds an item for each row of a CSV file to that project. It reads the same columns as the workspace import, listed above. A status matches one of the project's statuses by name, or, when its name points to a category such as "In progress" or "Closed", the first status of that category. Labels and people must already exist in the project and are matched by name. Before anything is added, the page shows how many items the file holds and which values match nothing, with the lines that use them, so you can fix the file or add the missing labels first. A file can hold at most 1,000 rows.

The items are created one by one with the `createItem` mutation, like items made by hand, so they also work offline and sync when the connection returns.

## Ask an AI assistant

The MCP server's `import_items` prompt adds items to a project you already have, from any data you give the assistant: an export from another tracker, a spreadsheet, or a list pasted into the chat. The assistant shows how it maps statuses, priorities, labels and people, along with the first few items, and creates the items only once you approve. It uses only existing labels, assigns people only when there's no doubt, and skips items that already exist. Connecting an assistant is described in [connecting-ai-assistants.md](connecting-ai-assistants.md).

## Run an SDK example

Both SDKs have an `import-csv` example that creates the items of an existing project from a CSV file with the columns Title, Description, Status, Priority and Labels. Without `--apply` (`-apply` in Go), it only prints what it would create and which values it couldn't map, so you can fix the file first:

- Go: [`examples/import-csv`](https://github.com/meadowboard/sdk-go/tree/main/examples/import-csv)
- TypeScript: [`examples/import-csv.ts`](https://github.com/meadowboard/sdk-js/blob/main/examples/import-csv.ts)

Each item is created with the `createItem` mutation, so it goes through the same permission checks as any other change. An agent whose autonomy is "Propose everything" proposes the items, and a person approves them in the review queue.
