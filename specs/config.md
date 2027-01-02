# Workspace configuration (draft)

Status: draft for maintainer review.

A workspace's configuration is everything that shapes how it works, as opposed to the work itself: projects with their statuses, labels, cycles, releases, item templates, intakes and members, teams, initiatives, custom fields, automations, shared views and installed apps. Agents that set up or adjust a workspace read it in one call instead of walking every list.

## Reading it

`GET /v1/config` (`getConfig`, MCP tool `get_config`, scope `projects:read`) returns a `WorkspaceConfig`:

| Field | Holds |
|---|---|
| `config_version` | How many configuration changes the workspace has had (see [Version](#version)). |
| `settings` | The workspace-wide settings (see [Settings](#settings)). |
| `projects` | Every project the caller can see, archived ones included, ordered by key. Each has its `statuses` (by position), `labels`, `cycles`, `releases`, `item_templates` (by name, `specs/item-templates.md`), `intakes` (by name, `specs/intakes.md`; empty for guests) and `member_actor_ids`: the same as `getProject` plus the templates and the explicit members. |
| `teams` | Every team, ordered by key, with its members. |
| `initiatives` | Every initiative (`specs/initiatives.md`), by name and then id, with the projects in it that the caller can see. Empty for guests. |
| `fields` | Custom fields (`specs/fields.md`): the workspace-wide ones first, then those of the projects in `projects`, each by position and id, archived ones included. |
| `automations` | Automations (`specs/automations.md`): the workspace-wide ones first, then those of the projects in `projects`, each by id, disabled ones included. |
| `views` | Shared views the caller can see, oldest first. Personal views are left out: they belong to one person, not to the workspace's setup. |
| `apps` | Installed apps, ordered by manifest id: id, manifest id, name, version, granted scopes and custom fields as in `App`. Secrets and webhook details are left out. |

The document is not paged: a workspace has few of each. Visibility follows `specs/permissions.md`: a private project the caller can't see, and its workflow, is missing, exactly as in `listProjects`.

## Settings

Every workspace has one set of settings (`WorkspaceSettings`), changed by owners and admins with `updateWorkspaceSettings`:

| Setting | Default | Meaning |
|---|---|---|
| `name` | none (`null`) | What people call the workspace. Clients show the host name while it is not set. |
| `default_locale` | `en` | The language the workspace uses where no person's own language applies, for example the names a setup playbook creates. |
| `timezone` | `UTC` | The IANA time zone the workspace plans in. |
| `week_starts_on` | `monday` | The first day of the week for calendars, cycles and charts: `monday`, `sunday` or `saturday`. |

People's own preferences (`specs/preferences.md`) win over these where both apply. `settings.updated` reaches every signed-in viewer that may read projects or items; its subject is the workspace (kind `settings`, id the workspace id).

## Version

`config_version` starts at 0 and goes up by one, in the same transaction, with every applied configuration mutation (one whose `x-meadowboard-mutation.config` is not null) that changed something. Rejected mutations, proposals and changes that change nothing leave it alone, as do item changes and personal settings. A client that prepared a change against one version can tell that the configuration changed since.

## Schema

`GET /v1/config/schema` (`getConfigSchema`, MCP tool `get_config_schema`, scope `projects:read`) describes how the configuration can be changed, so an agent needs nothing but this document and the configuration itself. It is generated from `specs/openapi/v1.yaml` and is the same for every workspace on a server version.

For each configured kind, in an order the kinds can be built in (`project`, `team`, `status`, `label`, `cycle`, `release`, `field`, `view`, `automation`, `item_template`, `intake`, `initiative`, then `settings`), it gives the entity's JSON Schema and every configuration mutation of that kind: its name, newest version, `op`, whether it is `reversible`, its risk, scopes, own rejection reasons and its args as a self-contained JSON Schema. References are inlined and `x-` extensions left out.

## Changing it

Configuration changes are the mutations whose `x-meadowboard-mutation.config` is not null (`specs/mutations/README.md`, Configuration). Every kind of entity in this document can be created, changed and, where the catalogue allows, removed by those mutations.

Several changes can be drafted together and applied as one, after a review, as a change set (`specs/change-sets.md`).
