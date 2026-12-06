# createChangeSet (version 1)

Draft configuration changes for an owner or admin to review and apply.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateChangeSetArgs` in `specs/openapi/v1.yaml`. Change sets are described in [`specs/change-sets.md`](../change-sets.md).

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `change_set_id` | string (uuid) | yes | Id of the new change set, a client-generated UUIDv7. |
| `title` | string | yes | What the change set does, in a few words. (1 to 200 characters) |
| `rationale_md` | string | no | Why the changes are proposed, for the reviewer. (at most 20000 characters) |
| `steps` | ChangeSetStep[] | yes | The configuration mutations, in the order they apply. (1 to 200 steps) |
| `source` | ChangeSetSource | no | The playbook and answers the steps were rendered from: `playbook_id`, `playbook_version` and `answers`. See [Source](../change-sets.md#source). |

Each step is `{name, version, args}`. `name` must be a configuration mutation (one whose `x-meadowboard-mutation.config` is not null, see [Configuration](README.md#configuration)), `version` one it accepts, and `args` must match its args schema once placeholders are replaced.

Wherever a step's args expect an id, `{"$new": "<alias>"}` may stand in for it. The server replaces each alias with a new UUIDv7 before validating, the same alias with the same id in every step, so a later step can name what an earlier step creates. An alias is 1 to 64 letters, digits, `_`, `.`, `:` or `-`, starting with a letter or digit. The stored steps hold only real ids, and the change set's `aliases` records the id chosen for each alias.

## Permissions

Scopes: `config:propose`; `projects:write` also allows drafting. Humans, agents and apps may draft change sets; guests may not (`permission.denied`). Drafting changes nothing, so agents may draft at every autonomy level. Only a human owner or admin can apply a change set.

The steps are not checked against the current configuration or the author's permissions when the change set is created: that happens when it is previewed and applied.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `mutation.unknown` | A step names a mutation that is unknown or is not a configuration mutation. `detail` is `/steps/<i>/name`. |
| `mutation.version_unsupported` | A step's version is not accepted. `detail` is `/steps/<i>/version`. |
| `mutation.args_invalid` | The args are invalid, a placeholder is malformed, or a step's args do not match its mutation's args schema. `detail` points at the field, for example `/steps/2/args/name`. |

## Effects

Events: `change_set.created`, visible to the author, owners and admins only.

Stores the change set with status `open`. Evidence (links, documents, answers from an interview) goes in the envelope's `evidence`.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

None. Change sets are not part of the sync snapshot; clients read them through `GET /v1/change-sets`.
