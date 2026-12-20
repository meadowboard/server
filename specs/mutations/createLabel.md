# createLabel (version 1)

Create a label in a project.

Status: draft for maintainer review. Shared rules are in [`README.md`](README.md). The args schema is `CreateLabelArgs` in `specs/openapi/v1.yaml`.

## Args

| Field | Type | Required | Notes |
|---|---|---|---|
| `label_id` | string (uuid) | yes | Id of the new label, a client-generated UUIDv7. |
| `project_id` | string (uuid) | yes | The project. |
| `name` | string | yes | (1–50 characters) |
| `color` | `gray` \| `red` \| `orange` \| `yellow` \| `green` \| `teal` \| `blue` \| `purple` \| `pink` | yes | Colour token. Clients map it to theme colours that meet the contrast rules. |
| `description` | string | no | What the label means, in one or two sentences, so people and agents pick the right label. Plain text. (at most 500 characters, default empty) |

## Permissions

Scopes: `projects:write`. The actor must also be allowed to see every entity the args name; one it may not see is reported as not found. Guests cannot use it. On a `private` project the actor must be a member of the project, unless its role is `owner` or `admin` (they can see every project).

This mutation cannot be proposed. Agents need autonomy level `auto` to use it; below that they are rejected with `permission.denied`. Apps are not limited by an autonomy level.

## Validation

Besides the [common reasons](README.md#rejections), the server rejects with:

| `reason_key` | When |
|---|---|
| `project.not_found` | The project does not exist or the actor cannot see it. |
| `project.archived` | The project is archived. |
| `label.name_taken` | The project already has a label with this name (compared case-insensitively). |

## Effects

Events: `label.created`.

## Concurrency

Creates a new entity, so there is nothing to conflict with. Replays are caught by `client_mutation_id`.

## Optimistic client effect

Insert the label.
