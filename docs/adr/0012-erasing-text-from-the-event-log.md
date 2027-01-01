# 12. Erasing text from the event log

Status: accepted

## Context

Every change is written as an event in the same transaction as the change itself (rule 5 in `AGENTS.md`), and the event log is the audit log, kept for the life of the workspace (`specs/events.md`). Item and comment events carry the whole text, so deleting an item hides it but leaves every title, description and comment it ever had in the log.

A log that can never forget can't honour a person's right to have their data erased (GDPR Art. 17), and can't help when someone pastes a password into an item. At the same time the log has to stay trustworthy: clients resume the sync feed by `seq`, apps resume the pull feed by `seq`, and the audit history must still say who did what and when.

We considered four ways:

1. **Delete the events.** Simple, but it leaves gaps in `seq`, changes what a resumed feed returns and loses the record of who did what. An erasure would also erase its own evidence.
2. **Crypto-shredding.** Encrypt each subject's text with its own key and throw the key away to erase. The log never changes, but every read of an event needs a key lookup, exports and imports must carry keys, the database can no longer search or index the text, and a lost key erases by accident. The cost falls on every request to support a rare one.
3. **A tombstone event only.** Append `item.erased` and let clients stop showing the text. Nothing is actually erased from the database.
4. **Erase the text in place.** Keep every event in its place with its `seq`, id, type, time, actor and subject, and replace only the text in its payload. Record the erasure as an event of its own.

## Decision

We erase text in place (option 4). The log is described as "append-only, with recorded erasure", never as immutable.

- No event is ever added out of order, removed or reordered. The only change a stored event can get is that the text in its payload is erased, its evidence removed and `erased_at` set.
- The database enforces this. A trigger refuses every delete, truncate and update of `events`, except an update in a transaction that declares an erasure and changes nothing but the payload, the evidence and `erased_at`. One store method declares it.
- Erasing is a second step after deleting, done only by owners and admins signed in with a session. Agents and apps can't erase and can't propose it.
- What is erased is decided per event type in `internal/domain`: text people, agents and apps wrote becomes an empty string or null, while ids, dates, numbers, statuses and the names of changed fields stay. A test walks the payload schemas in `specs/openapi` and fails when a text field of an erasable event is left, so a new field can't be forgotten.
- Everything else that holds a copy is erased with it: events that embed another event (`notification.created`), history brought by an import, proposals, stored results of conflicting mutations, and every export file of the workspace.
- The erasure is an event of its own (`item.erased`, `comment.erased`, `document.erased`, `project_update.erased`, `actor.erased`) with the person who did it as actor, so apps learn that they must delete their copies.
- A person is erased by replacing their name with a placeholder and removing what only they could see. Their actor stays, because the log and the content refer to it.
- An owner can put a project on hold, which blocks every erasure of what is or was in it, for example during a legal dispute. A hold and an erasure take the same lock, so they can't pass each other.

`specs/erasure.md` is the full contract.

## Consequences

- Sync and pull feeds keep working across an erasure: cursors stay valid and a client that resumes sees the erasure event, not a gap.
- The audit history still shows who created, changed, deleted and erased what, and when. It no longer shows what the text was.
- Each new event type with text needs an eraser, and each new copy of event text (a cache, an index, a new kind of export) must be added to the erasure. The payload test catches the first; the second needs care in review.
- Some copies can't be reached: clients that were offline until they reconnect, what apps stored, text someone copied elsewhere, and database backups until they expire (`docs/self-hosting.md`).
- Erasing is expensive, since it reads and rewrites every event of the content, and it discards the workspace's export files. It is meant to be rare.
