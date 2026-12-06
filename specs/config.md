# Workspace configuration (draft)

Status: draft for maintainer review.

A workspace's configuration is everything that shapes how it works, as opposed to the work itself: projects with their statuses, labels, cycles, releases and members, teams, shared views and installed apps. Agents that set up or adjust a workspace read it in one call instead of walking every list.

## Reading it

`GET /v1/config` (`getConfig`, MCP tool `get_config`, scope `projects:read`) returns a `WorkspaceConfig`:

| Field | Holds |
|---|---|
| `projects` | Every project the caller can see, archived ones included, ordered by key. Each has its `statuses` (by position), `labels`, `cycles`, `releases` and `member_actor_ids`, the same as `getProject` plus the explicit members. |
| `teams` | Every team, ordered by key, with its members. |
| `views` | Shared views the caller can see, oldest first. Personal views are left out: they belong to one person, not to the workspace's setup. |
| `apps` | Installed apps, ordered by manifest id: id, manifest id, name, version, granted scopes and custom fields as in `App`. Secrets and webhook details are left out. |

The document is not paged: a workspace has few of each. Visibility follows `specs/permissions.md`: a private project the caller can't see, and its workflow, is missing, exactly as in `listProjects`.

## Changing it

Configuration changes are the mutations whose `x-meadowboard-mutation.config` is not null (`specs/mutations/README.md`, Configuration). Every kind of entity in this document can be created, changed and, where the catalogue allows, removed by those mutations.
