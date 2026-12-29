# Workspace members and invitations (draft)

Status: draft for maintainer review. A person joins a workspace by accepting an invitation, and owners and admins manage everyone's role. Roles are defined in `specs/permissions.md`.

## Invitations

- Owners and admins invite people with `inviteMember`, by email address and role. Only owners may invite someone as `owner`.
- An invitation is stored in the workspace database, so the email address never leaves the workspace's own data. Its events are visible to owners and admins only.
- The server emails the person a link to the workspace's sign-in page, with the address filled in: `<workspace URL>/sign-in?email=<address>`. The email is localised in the inviter's locale (`email.invitation.*` in `locales/`). An invitation is valid for 14 days. At most one invitation per email address is pending at a time.
- The email is sent from the outbox (target `invitation_email`), so it survives a restart. A failed attempt is retried after 30 seconds, doubling up to an hour, 8 times in all. An invitation that was accepted, revoked or expired by then is not emailed.
- The server emails invitations only when a mail server is configured (`MB_SMTP_URL`) and it knows the workspace's URL: `https://<slug>.<MB_BASE_DOMAIN>/`, or `MB_PUBLIC_URL` for the default workspace (`specs/operations.md`). Otherwise the person accepts by requesting a sign-in code on the workspace themselves.
- The person accepts by signing in on the workspace with that address, by email code or by an OIDC provider that reports it as verified (`specs/auth.md`). Accepting:
  1. creates the account if the address has none, with the part of the address before `@` as its display name, the locale that best matches the sign-in request's `Accept-Language`, and the time zone `UTC`,
  2. creates the person's human actor in the workspace (`actor.created`), or enables it again if they were a member before (`actor.enabled`),
  3. adds the membership with the invited role (`member.added`) and marks the invitation accepted (`invitation.accepted`).
  These events have the new member as their actor and the inviter as `on_behalf_of`.
- `revokeInvitation` withdraws a pending invitation. Expired invitations simply stop working and need no event.

## Roles and removal

- `changeMemberRole` changes a member's role. `removeMember` removes a member. Owners and admins may use both, but only owners may give, change or take away the `owner` role. A workspace always keeps at least one owner (`member.last_owner`).
- Any member may remove themselves, unless they are the last owner.
- A removed person's human actor stays, so the history keeps its author, but it is disabled. Their sessions on the workspace end, and tokens acting on their behalf stop working, so their agents stop until an admin gives each one a new owner.
- Removing someone keeps their name in the history. `erasePerson` then erases their personal data (`specs/erasure.md`).
- A role change applies to the next request, also for agents and apps acting on the member's behalf. Whoever loses access to something gets `access.revoked` for it.

## Reading members

- `GET /v1/members` lists the workspace's human members with their actor, role and the time they joined. It needs `members:read` and is not available to guests. Email addresses are included only for owners and admins.
- `GET /v1/invitations` lists pending invitations, for owners and admins only.

## Where the data lives

The role lives in the control plane's `workspace_members` row, because a person signs in before any workspace database is chosen. The invitation and every event live in the workspace database. Since one transaction can't span both databases, a membership change runs in this order:

1. The workspace transaction stores the invitation or event, together with an outbox row targeting the control plane (`target = control_plane`).
2. In the same request, after that transaction commits, the server applies the outbox row to `workspace_members`. It is idempotent: `workspace_members.event_seq` records the `seq` of the last event applied, and an older change is skipped, so applying one again or late never undoes a newer one.
3. If the server stops between the two, the outbox delivers the change on its next run: when it starts, before it serves requests, and every 30 seconds after. If the control plane can't be reached in step 2, the mutation's result is stored as applied but the request answers `500`; the change is applied by the retry, and resending the mutation returns its stored result.

So a change is never applied without its event. A removal or downgrade is written to the control plane before the mutation's result is returned, so it takes effect for the next request.

Membership changes in a workspace are serialised: each one first applies any change still pending, so the last-owner check counts every committed change.
