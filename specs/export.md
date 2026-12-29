# Export and import (draft)

Status: draft for maintainer review. A workspace's data can leave Meadowboard, and come back, as one versioned JSON document. The format is lossless: exporting, importing into an empty workspace and exporting again gives the same document apart from `exported_at`, `seq` and the `source` block. The schema is `ExportDocument` in `specs/openapi/v1.yaml`. The endpoints are `createExport`, `getExport`, `createImport` and `getImport`.

## The document

```json
{
  "format": "meadowboard.export",
  "format_version": 1,
  "exported_at": "2026-12-02T21:00:00Z",
  "seq": 18234,
  "source": { "workspace_id": "0193…", "server_version": "0.4.0" },
  "projects": [ … ], "statuses": [ … ], "labels": [ … ], "cycles": [ … ], "releases": [ … ], "teams": [ … ],
  "items": [ … ], "item_links": [ … ], "comments": [ … ], "attachments": [ … ],
  "project_members": [ … ], "item_access": [ … ], "proposals": [ … ], "project_updates": [ … ], "item_templates": [ … ], "initiatives": [ … ], "documents": [ … ], "worklogs": [ … ], "project_links": [ … ],
  "actors": [ … ],
  "events": [ … ]
}
```

- Entities use the same schemas as the API and the snapshot (`Project`, `Item`, `Comment` and so on), so a tool that reads the API can read an export. Item bodies and comments are the stored Markdown, inline. Custom field values are part of each `Item`.
- `teams` lists the teams of the exported projects, with their members.
- `actors` lists every actor the rest of the document refers to, with `id`, `kind`, `display_name` and `status`. It never includes email addresses, credentials, tokens or webhook secrets.
- `events` is present only when the export asked for `include_events`. It holds the events about exported entities, in `seq` order.
- `format_version` changes only for incompatible changes. A reader rejects a version it does not know. New optional fields can appear within a version, and readers ignore fields they do not know.
- Arrays are sorted by `id` (and links by `from_item_id`, `to_item_id`, `kind`), and the document is written with sorted keys, so two exports of the same data are byte-identical apart from `exported_at`, `seq` and `source`.

## Exporting

`POST /v1/exports` starts an export job and answers `202` with an `ExportJob`. The body chooses what to export:

| Field | Meaning |
|---|---|
| `projects` | Project ids. Omit to export every project the caller can see. |
| `include_events` | Also include the audit events of the exported entities. Default `false`. |

The export contains exactly what the caller may see (`specs/permissions.md`), as of one `seq`: the same filter as a sync snapshot. An owner or admin therefore exports the whole workspace, and a member exports their own view. Restricted items are included only for callers with explicit access to them. Agents and apps need `projects:read` and `items:read`, and `comments:read` for comments.

`GET /v1/exports/{exportId}` returns the job. When `status` is `ready`, `download_url` is a signed URL (`downloadExport`, `GET /v1/exports/{exportId}/download?token=…`) valid for 24 hours that returns the document as `application/json` (gzip-compressed on the wire when the client accepts it). Each read of the job signs a new URL, never valid past the file's deletion. Only the caller who started the export can read the job; the signed URL is the only credential the download needs, so it works in a browser and must be handled like a password. The export file is deleted 7 days after it is ready, or as soon as an owner or admin erases content (`specs/erasure.md`), and the job's `status` is then `expired`.

Starting an export emits `export.created`, and it becoming ready emits `export.ready`, both with the job id and the caller as actor, so exports appear in the audit log.

## Importing

`POST /v1/imports` uploads a document (`application/json`, at most 1 GiB) with options in query parameters, and answers `202` with an `ImportJob`. Only owners and admins may import, and only with a session (not with an agent or app token).

| Option | Meaning |
|---|---|
| `dry_run` | Validate and report what would happen, without writing anything. Default `false`. |
| `id_conflict` | `reject` (default): an id that already exists in the workspace fails the import. `remap`: every imported entity gets a new UUIDv7, applied consistently to every reference in the document, including proposals' mutation args and the stored events. Actor ids are not remapped; step 2 below decides them. |
| `actor_map` | A JSON object, sent as the `actor_map` part of a `multipart/form-data` upload, that maps source actor ids to actors of this workspace. |

Processing:

1. **Validate everything first.** The format is checked first, then the document against `ExportDocument`. Ids must be unique within the document, and item numbers unique within each project. Every reference must resolve inside the document (to an entity of the right kind, and statuses, labels, cycles and releases to the item's own project) or, for actors, to the document's `actors` or the actor map. Project and team keys must be free in the workspace. Nothing is written if anything fails. The job ends `failed` with a list of `ImportProblem`s, each with a `reason_key` and a JSON pointer into the document (into the actor map for `import.actor_map_invalid`). A job reports at most 1000 problems.
2. **Actors.** A source actor in `actor_map` becomes that workspace actor. A source actor whose id is already an actor of the same kind in this workspace is that actor (ids are UUIDv7, so this happens only when data returns to where it came from). Any other source actor becomes a new disabled human actor with the source `display_name`, keeping its id unless the workspace already uses it: it keeps history readable, but it cannot sign in or act. Agents and apps are never imported as working actors, because their credentials are not in the document.
3. **Write in one transaction per project.** Entities keep their ids (unless `remap`), item numbers, ranks, timestamps, versions and provenance (`created_by_actor_id`, comment authors, proposal proposers), mapped through the actor rules above. Every created entity emits its normal creation event (`project.created`, `item.created`, `comment.created`, `project_update.posted`, `item_template.created`, `initiative.created`, `document.created`, `worklog.logged`, `project_link.added` and so on). Replies are written after the comments they answer; a reply must answer a top-level comment of the document on the same item. A comment's reactions follow its `comment.created` (which carries none) as one `comment.reaction_added` per person and emoji, in their original order; a reaction that is not one emoji, or a repeated emoji or person, makes the document `import.invalid`. The importer is the event actor, and the envelope's `import_id` names the job. Sync clients and webhooks see the import as ordinary new data. New actors and the document's teams are written first, together with the switch to `applying`. Statuses arrive inside `project.created`, and each item's parent is written before it. Initiatives with their projects, item links (which may join two projects), the stored history and `import.completed` are written last, in one transaction that also ends the job. A job interrupted part-way continues with the first project it has not written; ids are decided once, before anything is written, so a retry writes the same ones. A job that fails three attempts ends `failed`.
4. **Events in the document** are not replayed. They are stored with the import as read-only history, with ids mapped like the rest of the document. `getItemTimeline` shows the history of an item after its own events (it is older), newest first, each event marked `imported: true` and carrying the `import_id` of the import that brought it. The same rules as for live events decide what a caller sees: comment events need `comments:read`, `item.access_*` events need explicit access to the item, and link events need the other item to be visible.

`GET /v1/imports/{importId}` returns the job with its `status` (`validating`, `applying`, `done`, `failed`), counts per entity kind (`actors` counts the disabled people it creates), and the problems found. A dry run ends `done` with the counts it would have written. Like `createImport`, it is for owners and admins with a session; an unknown id answers `404` with `import.not_found`.

### Import reasons

| `reason_key` | When |
|---|---|
| `import.format_unknown` | `format` is not `meadowboard.export`, or `format_version` is unknown. |
| `import.invalid` | The document does not match `ExportDocument`. |
| `import.reference_missing` | A reference points to an entity that is neither in the document nor mapped. |
| `import.id_conflict` | An id already exists in the workspace and `id_conflict` is `reject`. |
| `import.project_key_taken` | A project key is already used in the workspace. |
| `import.team_key_taken` | A team key is already used in the workspace. |
| `import.initiative_name_taken` | An initiative name is already used in the workspace (compared case-insensitively). |
| `import.actor_map_invalid` | The actor map names an actor that does not exist or maps two kinds that differ. |
| `import.too_large` | The document is over the size limit. The upload answers `413` with this key. |

## Round-trip tests

The server's test suite exports a fixture workspace that uses every entity kind and field, imports it into an empty workspace, exports again, and compares the two documents byte for byte, ignoring `exported_at`, `seq` and `source`. Any new field in an exported schema must be added to the fixture, so the test proves it survives.
