# Erasing content (draft)

Status: draft for maintainer review. The event log is append-only, with recorded erasure: no event is ever added, removed or reordered after the fact, and the only thing that can change in a stored event is that its text is erased. This page says who may erase what, what an erasure removes and what stays.

Erasure exists because a log that can never forget cannot honour a person's right to have their data erased (GDPR Art. 17), and cannot help when someone pastes a password into an item.

## Erasing an item or a comment

Erasing takes two steps, so nobody erases something by mistake while tidying up:

1. Delete the item ([`deleteItem`](mutations/deleteItem.md)) or the comment ([`deleteComment`](mutations/deleteComment.md)). It disappears for everyone, and its text stays in the event log.
2. A workspace owner or admin erases it ([`eraseItem`](mutations/eraseItem.md), [`eraseComment`](mutations/eraseComment.md)). Its text is gone from the workspace's database. This can't be undone.

Only a person signed in with a session may erase. Agents and apps can't, and can't propose it.

Owners and admins find what was deleted with `GET /v1/deleted-content`: the kind, reference, last title, author, when and by whom it was deleted, whether it was erased, and whether a hold keeps it. A comment's text is not in the list. What was deleted together with its item is not listed separately, because erasing the item covers it.

### What is erased

Erasing an item covers the item and everything that was deleted with it or removed from it before: its comments, attachments, worklogs and proposals. Erasing a comment covers the comment and the proposals about it. Replies are comments of their own and are erased separately.

| Where | What happens |
|---|---|
| Event payloads | Every text a person, agent or app wrote becomes an empty string or `null`: titles, bodies, acceptance criteria, custom field values, attachment names and links, worklog notes, and the args, rationale, review notes and conflicting values of proposals. |
| Evidence stored with the events | Removed. |
| Events that carry a copy of another event (`notification.created`) | The copy is erased the same way. |
| History brought by an import (`export.md`, Importing) | Erased the same way. |
| Proposals | A proposal about the content that is still stored, such as the approved proposal that created the item, is deleted. |
| Stored results of mutations that conflicted on the item | The current values they carry are removed, except the version. |
| Export files | Every export file of the workspace made before the erasure is deleted, because it may hold a copy. The export then reads as `expired` and can be started again. An export that is being made starts over. |

### What stays

- Every event stays in its place with its `seq`, `id`, `type`, `occurred_at`, `actor`, `on_behalf_of`, `subject` and `mutation`.
- In the payload, what isn't text stays: ids, dates, numbers, versions, statuses, labels, reactions and the names of the fields that changed.
- An event whose text was erased carries `erased_at` in its envelope. Clients show that the text was erased, not that it was empty.
- The erasure is an event of its own, `item.erased` or `comment.erased`, with the person who did it as its actor. It never says what the text was.

### What it can't reach

- **Clients** dropped the item or comment when they received its deletion, and keep no copy of its events. A client that was offline does so when it reconnects.
- **Apps** that received the content by webhook or through the API may have stored it. They get `item.erased` or `comment.erased` by webhook when they subscribe to it, and must then delete their copies. Issues and comments an app wrote to another service have to be removed there.
- **Text someone copied elsewhere**, such as another item, a document or a downloaded export, is not found or changed. Importing an old export brings its content back.
- **Database backups** keep the text until they expire. See `docs/self-hosting.md`.

## Holds

Sometimes content must be kept, for example during a legal dispute. A workspace owner can put a project on hold with [`setErasureHold`](mutations/setErasureHold.md), and only an owner can release it. While the hold is set, nothing that is in the project or ever was can be erased: `eraseItem` and `eraseComment` are rejected with `erasure.held`. A hold and an erasure can't pass each other: whichever comes first is complete before the other starts.

Setting and releasing a hold are events that only owners and admins receive. They see the current holds with `GET /v1/erasure-holds`. Other members aren't told that a project is on hold.

## The database's guard

The database itself refuses to delete or truncate events, and refuses every update except one that sets `erased_at` and touches nothing but the payload and the evidence, in a transaction that declares an erasure. One store method does this.

## New text in events

A change that adds a text field to an event payload must also say how it is erased. A test walks the payload schemas of everything an erasure covers and fails for a text field that is left.
