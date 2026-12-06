# Configuration change sets (draft)

Status: draft for maintainer review.

A change set is a list of configuration changes drafted together, reviewed together and applied together. It is how an agent sets up or reshapes a workspace without being allowed to change it: the agent drafts, an owner or admin reads the steps and applies them. Change sets are separate from proposals, which hold one change to one item.

## Steps

A change set holds 1 to 200 steps, applied in order. Each step is an ordinary configuration mutation, `{name, version, args}`, exactly as it would be submitted on its own: one whose `x-meadowboard-mutation.config` is not null (`specs/mutations/README.md`, Configuration). Nothing can be configured in a change set that cannot be configured through the catalogue, and `GET /v1/config/schema` describes every step an author can use (`specs/config.md`).

## Ids

Entities a step creates get ids like any other: UUIDv7 values that a later step can name. Because generating UUIDv7 values is awkward for language models, wherever a step's args expect an id, `{"$new": "<alias>"}` may stand in for it. When the change set is stored, the server replaces every alias with one new UUIDv7, the same alias with the same id across all steps, and records the mapping in the change set's `aliases`. The stored steps hold only real ids. A JSON object can never be a valid id, so the replacement needs no knowledge of the args schemas.

## Lifecycle

| Status | Meaning |
|---|---|
| `open` | Drafted and waiting for review. |
| `applied` | An owner or admin applied every step. |
| `discarded` | Its author or an owner or admin dropped it. |

A change set is created with `createChangeSet`, changed with `updateChangeSet` and dropped with `discardChangeSet`, which its author, the person an agent drafted it for, and owners and admins may do while it is `open`. Drafting checks that each step names a configuration mutation and that its args match the schema; whether the steps fit the current configuration is checked when the change set is previewed and applied.

## Who sees and writes them

- Drafting needs the `config:propose` scope, or `projects:write`, which also allows it. Sessions have both; tokens get them explicitly. Guests cannot draft. Drafting is never held back by an agent's autonomy level, because it changes nothing.
- Owners and admins see every change set. Anyone else sees only the ones they wrote, whether directly or through an agent acting for them. A change set the caller cannot see is `change_set.not_found`.
- Reading needs `config:propose` or `projects:write`: `GET /v1/change-sets` (`listChangeSets`, MCP tool `list_change_sets`), newest first and optionally filtered by `status`, and `GET /v1/change-sets/{id}` (`getChangeSet`, MCP tool `get_change_set`).
- `change_set.*` events reach the same people, and only tokens with `config:propose` or `projects:write`.

Change sets are not part of the sync snapshot: they are read online.
