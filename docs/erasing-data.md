# Erasing data

Deleting something in Meadowboard hides it from everyone, but its text stays in the workspace's log, which keeps who did what and when. Erasing removes the text for good. Owners and admins use it for two things:

- **Someone asks to have their data erased**, for example under GDPR Art. 17, after they left.
- **Something was written that must not be kept**, such as a password pasted into an item.

Erasing can't be undone. The log still shows that the content existed, who wrote and changed it, who deleted it and who erased it. It no longer shows what the text was. The full rules are in [`specs/erasure.md`](../specs/erasure.md), and [ADR 0012](adr/0012-erasing-text-from-the-event-log.md) explains why it works this way.

## What can be erased

| What | First | Then |
|---|---|---|
| An item, with its comments, attachments, logged work and proposals | Delete the item | Erase it |
| A comment | Delete the comment | Erase it |
| A document, with every version of its title and text | Delete the document | Erase it |
| A project update | Delete the update | Erase it. Its health stays. |
| A person's name, email address and personal settings | Remove them from the workspace | Erase them |

Only owners and admins can erase, and only when signed in to the web client. Agents and apps can't, even when an admin asks them to.

## Erase deleted content

1. Delete what has to go, if nobody has yet.
2. Open **Settings**, then **Erase data**. **Deleted content** lists what was deleted, latest first, with who wrote it and who deleted it. Filter by project or author to find it.
3. Choose **Erase**, read what will be erased, and choose **Erase for good**.

To find everything one person wrote, filter **Written by** by their name. An item's comments are erased with the item, so they aren't listed on their own once the item is deleted.

## Erase a person's data

1. Remove the person from the workspace under **Members**.
2. Under **Settings**, **Erase data**, the person appears in **People who left**. Choose **Erase**.

Their name becomes "Erased person" everywhere, and their email address, sessions, notifications, devices, personal views and other settings are deleted. If their account belongs to no other workspace on the server, it is deleted too. What they wrote stays under "Erased person", because it belongs to the workspace. Delete and erase what has to go, as above. Their name can still be in text others wrote, for example where they were mentioned.

## Keep a project from being erased

Sometimes content must be kept, for example during a legal dispute. An owner can put a project on hold under **Settings**, **Erase data**, **Projects on hold**. While it is on hold, nothing that is or ever was in the project can be erased, and neither can the people who worked in it. Only an owner can release the hold. Other members aren't told about it.

## What erasing can't reach

- **Backups** keep the text until they expire. Keep them only as long as you need, and after restoring one, erase again what was erased since it was made ([`self-hosting.md`](self-hosting.md)).
- **Apps** may have stored a copy. They are told about every erasure and must delete their copies, but text an app wrote to another service, such as a GitHub issue, has to be removed there.
- **Copies people made**, such as text pasted into another item or a downloaded export. Every export file stored in the workspace is deleted when something is erased, and can be made again.
- **Other text** than the kinds in the table above, such as release notes or initiative descriptions. Edit it instead.

Erasing every copy of personal data may have legal requirements beyond this. Check them with whoever advises you on data protection.
