# Erasing content (draft)

Status: draft for maintainer review. The event log is append-only, with recorded erasure: no event is ever added, removed or reordered after the fact, and the only thing that can change in a stored event is that its text is erased. This page says who may erase what, what an erasure removes and what stays.

Erasure exists because a log that can never forget cannot honour a person's right to have their data erased (GDPR Art. 17), and cannot help when someone pastes a password into an item.

## Erasing an item, a comment, a document or a project update

Erasing takes two steps, so nobody erases something by mistake while tidying up:

1. Delete the item ([`deleteItem`](mutations/deleteItem.md)), the comment ([`deleteComment`](mutations/deleteComment.md)), the document ([`deleteDocument`](mutations/deleteDocument.md)) or the project update ([`deleteProjectUpdate`](mutations/deleteProjectUpdate.md)). It disappears for everyone, and its text stays in the event log.
2. A workspace owner or admin erases it ([`eraseItem`](mutations/eraseItem.md), [`eraseComment`](mutations/eraseComment.md), [`eraseDocument`](mutations/eraseDocument.md), [`eraseProjectUpdate`](mutations/eraseProjectUpdate.md)). Its text is gone from the workspace's database. This can't be undone.

Only a person signed in with a session may erase. Agents and apps can't, and can't propose it.

Owners and admins find what was deleted with `GET /v1/deleted-content`: the kind, reference, last title, author, when and by whom it was deleted, whether it was erased, and whether a hold keeps it. The text of a comment or project update is not in the list. What was deleted together with its item is not listed separately, because erasing the item covers it.

### What is erased

Erasing an item covers the item and everything that was deleted with it or removed from it before: its comments, attachments, worklogs and proposals. Erasing a comment covers the comment and the proposals about it. Replies are comments of their own and are erased separately. Erasing a document covers every version of its title and body, and erasing a project update covers its body.

| Where | What happens |
|---|---|
| Event payloads | Every text a person, agent or app wrote becomes an empty string or `null`: titles, bodies, acceptance criteria, custom field values, attachment names and links, worklog notes, and the args, rationale, review notes and conflicting values of proposals. |
| Evidence stored with the events | Removed. |
| Events that carry a copy of another event (`notification.created`) | The copy is erased the same way. |
| History brought by an import (`export.md`, Importing) | Erased the same way. |
| Proposals | A proposal about the content that is still stored, such as the approved proposal that created the item, is deleted. |
| Stored results of mutations that conflicted on the item or document | The current values they carry are removed, except the version. |
| Export files | Every export file of the workspace made before the erasure is deleted, because it may hold a copy. The export then reads as `expired` and can be started again. An export that is being made starts over. |

### What stays

- Every event stays in its place with its `seq`, `id`, `type`, `occurred_at`, `actor`, `on_behalf_of`, `subject` and `mutation`.
- In the payload, what isn't text stays: ids, dates, numbers, versions, statuses, labels, reactions and the names of the fields that changed.
- An event whose text was erased carries `erased_at` in its envelope. Clients show that the text was erased, not that it was empty.
- The erasure is an event of its own, `item.erased`, `comment.erased`, `document.erased` or `project_update.erased`, with the person who did it as its actor. It never says what the text was.

### What it can't reach

- **Clients** dropped the item or comment when they received its deletion, and keep no copy of its events. A client that was offline does so when it reconnects.
- **Apps** that received the content by webhook or through the API may have stored it. They get `item.erased`, `comment.erased`, `document.erased`, `project_update.erased` or `actor.erased` by webhook when they subscribe to it, and must then delete their copies. Issues and comments an app wrote to another service have to be removed there.
- **Text someone copied elsewhere**, such as another item, a document or a downloaded export, is not found or changed. Importing an old export brings its content back.
- **Database backups** keep the text until they expire. See `docs/self-hosting.md`.

## Erasing a person

An owner or admin erases the personal data of someone who left with [`erasePerson`](mutations/erasePerson.md). The person must not be a member any more: remove them first with [`removeMember`](mutations/removeMember.md). People an import brought (`export.md`) can be erased too, but not agents or apps.

| Where | What happens |
|---|---|
| Their actor | It stays, because the log and the content refer to it. Its name becomes a placeholder and it is marked `erased`; clients show a translated text such as "Erased person". Its link to the account is removed. |
| Event payloads | Their name in `actor.created` and their email address in `invitation.created` become an empty string. So do the names and descriptions of their personal views, and the filters of these views are emptied. The events carry `erased_at`. |
| Invitations to their email address | Deleted, also a pending one. |
| What only they could see | Deleted: notifications and their settings, devices for push, preferences, favourites, watched items, followed projects, a running timer and personal views. |
| Their account | In every case, what it holds about this workspace is deleted: sessions, sign-in codes, the sign-in history and sign-in through the workspace's own OIDC provider. If the account belongs to no other workspace, it is deleted with its email address, name, passkeys and everything else. |
| Export files | Deleted, as when content is erased. |

What they wrote stays, under the placeholder name: items, comments and other content belong to the workspace. Delete and erase what has to go; `GET /v1/deleted-content` can list what one person wrote. Their name can still be in text that others wrote, for example where they were mentioned. Agents they owned keep the names they were given, which an admin can change.

The erasure is recorded as `actor.erased` with who did it and when. If the person comes back later, they get a new actor that has no link to the old one.

## Holds

Sometimes content must be kept, for example during a legal dispute. A workspace owner can put a project on hold with [`setErasureHold`](mutations/setErasureHold.md), and only an owner can release it. While the hold is set, nothing that is in the project or ever was can be erased, and neither can a person who did anything in it: `eraseItem`, `eraseComment`, `eraseDocument`, `eraseProjectUpdate` and `erasePerson` are rejected with `erasure.held`. A hold and an erasure can't pass each other: whichever comes first is complete before the other starts.

Setting and releasing a hold are events that only owners and admins receive. They see the current holds with `GET /v1/erasure-holds`. Other members aren't told that a project is on hold.

## The database's guard

The database itself refuses to delete or truncate events, and refuses every update except one that sets `erased_at` and touches nothing but the payload and the evidence, in a transaction that declares an erasure. One store method does this.

## New text in events

A change that adds a text field to an event payload must also say how it is erased. A test walks the payload schemas of everything an erasure covers and fails for a text field that is left.
