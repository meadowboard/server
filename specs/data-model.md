# Data model (draft)

Status: draft for maintainer review. All IDs are UUIDv7. All timestamps are UTC `timestamptz`. Every table carries `created_at`, except `custom_field_values` and `outbox`. The tables of entities that clients sync or that mutations change (`actors`, `agents`, `apps`, `teams`, `views`, `projects`, `statuses`, `labels`, `fields`, `automations`, `item_templates`, `initiatives`, `cycles`, `releases`, `items`, `comments`, `proposals`) also carry `updated_at` and `version` (an integer, incremented on every change, used for optimistic concurrency and three-way merge). Credential and delivery tables (`account_credentials`, `sessions`, `oauth_clients`, `tokens`, `outbox`) change only through their own timestamps (`last_used_at`, `revoked_at`, `delivered_at`) and have no `version`. `custom_field_values` has `updated_at` but no `version`; a change to one is detected through the item's events (see `setCustomFieldValue`).

## Control-plane database (one per deployment)

| Table | Purpose | Key columns |
|---|---|---|
| `accounts` | Human identities across workspaces | id, email (unique, citext), display_name, locale, time_zone, webauthn_user_handle (unique, 32 random bytes, set with the first passkey), created_at |
| `account_credentials` | Login methods | id, account_id, kind (`email_code` \| `passkey` \| `oidc`), passkey_credential_id (unique), passkey_public_key, passkey_sign_count, passkey_record (the full WebAuthn credential record as JSON: flags, transports, attestation), oidc_provider_id + oidc_subject (unique together), name (passkeys), created_at, last_used_at |
| `oidc_providers` | Configured OIDC IdPs | id, name, issuer, client_id, client_secret_ref (`config` for a deployment provider, whose secret stays in `MB_OIDC_PROVIDERS`), workspace_id (null = deployment-wide); issuer is unique per workspace_id |
| `workspaces` | Tenants | id, slug (unique), name, region, db_dsn_ref, status (`active` \| `suspended` \| `deleting`), plan (nullable) |
| `workspace_members` | Account ↔ workspace | workspace_id, account_id, role (`owner` \| `admin` \| `member` \| `guest`), event_seq (the workspace event that last changed it, see `specs/members.md`) |
| `sessions` | Web sessions (`specs/auth.md`) | id, account_id, workspace_id, token_hash (unique; the token itself is never stored), credential_kind, created_at, authenticated_at, last_seen_at, expires_at, user_agent |
| `auth_challenges` | WebAuthn ceremonies and OIDC sign-ins in progress (`specs/auth.md`, Passkeys and OIDC) | id, kind (`passkey_assertion` \| `passkey_registration` \| `oidc`), workspace_id, account_id and session_id (passkey registration and linking an OIDC provider), state (the challenge and what the server expects; for OIDC the provider, PKCE verifier, nonce, return path and a hash of the browser's `mb_oidc` cookie), created_at, expires_at, used_at |
| `email_codes` | Pending sign-in codes (`specs/auth.md`) | id, email, workspace_id, code_hash (the code itself is never stored), attempts, created_at, expires_at, used_at |
| `account_audit` | Sign-ins, sign-outs and credential changes | id, account_id, workspace_id (nullable), kind (`sign_in` \| `sign_out` \| `passkey_added` \| `passkey_removed` \| `oidc_linked`), method, session_id, credential_id (credential changes), created_at |

The control plane never stores workspace content. IDs and timestamps are supplied by the server; no column defaults to a generated ID or the database clock.

The control-plane and workspace schemas are applied by forward-only migrations in `internal/store/migrations/` (see `docs/adr/0001-schema-migrations.md`). Every database also has a `schema_migrations` table that records the applied migrations.

## Workspace database (one per workspace)

### Actors

| Table | Purpose | Key columns |
|---|---|---|
| `actors` | Everything that can act | id, kind (`human` \| `agent` \| `app`), account_id (humans, except imported people), display_name, status (`active` \| `disabled`) |
| `agents` | Agent details | actor_id, owner_actor_id (the human responsible), description, autonomy_level (`propose` \| `auto_low_risk` \| `auto`), model_hint, granted_scopes (text[], the most its tokens may carry), builtin (`setup_assistant` or `automations` for an agent the server creates and runs itself, otherwise null; unique per owner and kind), paused_at (set while a person has paused it, `pauseAgent`) |
| `invitations` | Pending and past invitations (`specs/members.md`) | id, email (compared case-insensitively), role, invited_by_actor_id, created_at, expires_at, accepted_at, accepted_actor_id, revoked_at; at most one pending row per email, where pending means not accepted, not revoked and not expired |
| `apps` | Installed apps, and uninstalled ones, whose row stays so that installing again re-enables the same actor | actor_id, app_key (the manifest `id`, unique; `manifest_id` in the API), manifest (JSONB, validated against `AppManifest`), manifest_version, manifest_url, installed_by, installed_at, uninstalled_at, granted_scopes (text[]), available_version and available_scopes (a pending update), manifest_problem, signing_secret_ref (sealed with `MB_SECRET_KEY`), previous_signing_secret_ref and its expiry (see `specs/webhooks.md`), catalogues (JSONB: the app's message catalogues by locale, fetched with the manifest) |
| `workspace_settings` | One row of workspace-wide settings | name (nullable; the control-plane `workspaces.name` is a separate operator label that no API reads or writes), default_locale, timezone, week_starts_on, version, config_version (how many configuration changes the workspace has had; see `specs/config.md`), created_at, updated_at |
| `oauth_clients` | Credentials agents and apps use to get tokens, and registered public clients (`specs/auth.md`) | id (the client_id), kind (`agent` \| `app` \| `registered`), actor_id (null exactly for registered clients), secret_hash (the secret itself is never stored; null exactly for registered clients), name and redirect_uris (registered clients), created_at, last_used_at, revoked_at |
| `oauth_grants` | A person's approval of a client (`specs/auth.md`) | id, client (an `oauth_clients` id or a metadata document URL), actor_id (the agent or app), on_behalf_of_actor_id, scopes, resource, refresh_token_hash, refresh_family_id, refresh_expires_at, created_at, last_used_at, revoked_at |
| `oauth_requests` | Pending authorization requests and codes | id, client, redirect_uri, code_challenge, state, scopes, resource, created_at, expires_at, decided_at, decided_by_actor_id, grant_id (set when approved), code_hash, code_expires_at, code_used_at |
| `oauth_used_refresh_tokens` | Refresh tokens replaced by a newer one, so presenting one again revokes its grant (`specs/auth.md`) | token_hash (the token itself is never stored), grant_id, used_at |
| `tokens` | OAuth 2.1 tokens for agents and apps | id, actor_id, on_behalf_of_actor_id, client_id, grant_id (null for client credentials), resource, token_hash (the token itself is never stored), scopes, expires_at, revoked_at |

### Work

| Table | Purpose | Key columns |
|---|---|---|
| `projects` | Containers of items | id, key (e.g. `MDW`; 2–10 upper-case letters or digits, starting with a letter), name, visibility (`workspace` \| `private` \| `public`), description_md, lead_actor_id, features (see Rules), team_id (at most one team, see Rules), next_item_number (taken under the project row lock), archived_at |
| `items` | Tasks, bugs, etc. | id, project_id, number (per-project sequence), title, body_md, status_id, priority (0–4, see Rules), assignee_actor_id, cycle_id, release_id, parent_item_id, start_on and due_on (dates, see Rules), estimate (see Rules), rank (ordering within the project, see Rules), confidential (bool), embargo_until, archived_at (see Rules), created_by, version |
| `statuses` | Workflow states, owned by one project | id, project_id, name_key (default statuses, translated), name (custom name; exactly one of name_key and name is set), category (`backlog` \| `todo` \| `in_progress` \| `done` \| `cancelled`), position |
| `labels`, `item_labels` | Labels | id, project_id, name (unique per project, case-insensitive), color_token (`gray` \| `red` \| `orange` \| `yellow` \| `green` \| `teal` \| `blue` \| `purple` \| `pink`) |
| `teams`, `team_members` | Groups of people and agents with the projects they work on (see specs/teams.md) | id, key (unique, like project keys), name, description_md, color_token; team_members: team_id, actor_id, added_by |
| `views` | Saved views (see specs/views.md) | id, name, scope_kind (`workspace` \| `team` \| `project`), team_id, project_id, owner_actor_id, shared, layout, filter (JSONB, specs/filters.md), group_by, sub_group_by, order_field, order_desc, properties |
| `project_members` | Who may see a `private` project, and which projects a guest may see (see specs/permissions.md) | project_id, actor_id, added_by |
| `item_access` | Explicit access to a confidential or embargoed item (see specs/permissions.md) | item_id, actor_id, granted_by |
| `item_links` | Relations | from_item_id, to_item_id, kind (`blocks` \| `relates` \| `duplicates`) |
| `cycles` | Time boxes | id, project_id, name, starts_on, ends_on |
| `releases` | Named deliveries of a project, such as versions (see Rules) | id, project_id, name (unique per project, case-insensitive), description_md, starts_on, target_on, released_at (null while unreleased) |
| `initiatives`, `initiative_projects` | Workspace-wide goals that group projects (`specs/initiatives.md`) | id, name (unique, case-insensitive), description_md, status (`planned` \| `active` \| `completed`), lead_actor_id, target_on; initiative_projects: initiative_id, project_id. Deleted, not archived |
| `item_templates` | Starting points for new items of a project (`specs/item-templates.md`) | id, project_id, name (unique per project, case-insensitive), title, body_md, priority, estimate. Deleted, not archived |
| `item_template_labels` | Labels a template gives new items | template_id, label_id (deleting the label removes the row) |
| `project_updates` | Posts on how a project is going | id, project_id, author_actor_id, on_behalf_of_actor_id, health (`on_track`, `at_risk` or `off_track`), body_md |
| `comments` | Discussion | id, item_id, author_actor_id, on_behalf_of_actor_id, body_md, edited_at |
| `comment_reactions` | Emoji reactions on comments, at most one per person, comment and emoji, and at most 20 different emoji per comment. The API shows them on the comment as `reactions`, grouped by emoji | comment_id, actor_id, emoji |
| `attachments` | Links to external files, never the files themselves | id, item_id, source_app_actor_id, url, name, mime_type, preview_url, created_by, created_at |
| `item_watches` | Who watches an item, for notifications (see specs/notifications.md, Watching). Humans only | item_id, actor_id, watching, explicit (set by `watchItem` or `unwatchItem`; automatic rows never override it) |
| `notifications` | Each person's inbox (see specs/notifications.md). Text is never stored | id, recipient_actor_id, reason, event_seq (the event it is about; one notification per recipient and event), item_id, created_at, read_at, archived_at (set by `archiveNotifications`; archived notifications leave the inbox), snoozed_until (set by `snoozeNotifications`; hidden from the inbox until then) |
| `favorites` | Each person's pinned projects, teams, views, cycles and releases (see specs/favorites.md). Targets are not foreign keys; reads leave out what is gone or hidden | actor_id, position, kind, target_id |
| `preferences` | Each person's display preferences (see specs/preferences.md); a missing row means `system` | actor_id, key, value |
| `notification_preferences` | Whether each notification reason is also pushed to a person's devices; a missing row means the default | actor_id, reason, push |
| `notification_push_pauses` | Until when a person has paused all pushes; a missing row means not paused | actor_id, paused_until |
| `notification_quiet_hours` | A person's daily window without pushes; a missing row means none | actor_id, starts_at, ends_at (HH:MM), time_zone (IANA) |
| `push_subscriptions` | Devices registered for push notifications (see specs/notifications.md, Push delivery) | id, actor_id, channel (`web_push`), endpoint (unique), p256dh, auth_secret, device_label, last_used_at |
| `fields` | Custom fields defined in the workspace (`specs/fields.md`) | id, project_id (null for workspace-wide), key, name, type, options (JSONB), position, archived_at, version, updated_at. Archived, never deleted |
| `automations` | Rules that run item mutations when items change (`specs/automations.md`) | id, project_id (null for every project), name, enabled, trigger_event, trigger_changed, trigger_filter (JSONB), actions (JSONB), run_as_actor_id, disabled_reason, consecutive_failures, last_failure_at, last_failure_reason, last_failure_action, version, updated_at. Deleted, not archived; events keep their id |
| `custom_field_values` | Custom field values | item_id, namespace (the app's manifest `id`, or `workspace` for fields defined in the workspace), key, value (JSONB) |

### Supervision

| Table | Purpose | Key columns |
|---|---|---|
| `proposals` | Changes awaiting review | id, project_id, item_id (nullable for new items), proposer_actor_id, on_behalf_of_actor_id, mutation_name, mutation_version, mutation_args (JSONB), base_item_version, evidence (JSONB: commits, PRs, test results, links), rationale_md, status (`open` \| `approved` \| `rejected` \| `superseded` \| `conflict`), reviewed_by, reviewed_at, review_note_md |
| `change_sets` | Configuration changes drafted together for review | id, title, rationale_md, author_actor_id, on_behalf_of_actor_id, status (`open` \| `applied` \| `discarded`), steps (JSONB: ordered `{name, version, args}` configuration mutations), aliases (JSONB: alias to the id the server chose), evidence (JSONB), source (JSONB, nullable: the playbook id, version and answers the steps were rendered from), created_at, updated_at, version. See `specs/change-sets.md` |

Agent statistics (`getAgentStats`) are not stored. They are counted per request from `proposals` and `events`, under the caller's visibility, so they never count a proposal or event the caller may not see.

### Events and integration

| Table | Purpose | Key columns |
|---|---|---|
| `events` | Append-only audit log and sync stream | seq (identity, the global cursor), id, type, schema_version, actor_id, on_behalf_of_actor_id, subject_kind, subject_id, subject_project_id, mutation_name and client_mutation_id (both set or both null), payload (JSONB, validated against the event schemas in specs/openapi/v1.yaml), visibility_scope (`admins` \| `agent_owner` \| `person`), audience_actor_id (the one person a `person` event is delivered to, set exactly then), occurred_at, evidence (JSONB, what an agent or app attached to the mutation), import_id (the import that wrote it), automation_id (the automation whose run caused it; no foreign key, so the event outlives the automation) |
| `exports` | Export jobs (`specs/export.md`) | id, actor_id, on_behalf_of_actor_id, the role and scopes the export reads with, projects (null for every visible project), include_events, status (`running` \| `ready` \| `failed`), seq, counts, document (gzip, deleted at expires_at), download_key (signs download URLs; never returned), created_at, ready_at, expires_at |
| `imports` | Import jobs (`specs/export.md`) | id, actor_id, on_behalf_of_actor_id, dry_run, remap, actor_map, status (`validating` \| `applying` \| `done` \| `failed`), document (gzip; the prepared document once validated, deleted when finished), applied_projects (the projects already written, so a retry continues), attempts, lease_until, counts, problems, created_at, finished_at |
| `imported_events` | Events from an imported document, kept as read-only history and never replayed | import_id, position, subject_id, item_id (for the item's timeline), occurred_at, event (the source event as JSON, ids mapped like the rest of the document) |
| `outbox` | Delivery queue | event_seq, target (`webhook:<app>` \| `control_plane` (membership changes, `specs/members.md`) \| `invitation_email` (`specs/members.md`) \| `push:<subscription id>` (`specs/notifications.md`) \| `automation:<automation id>` (a run, `specs/automations.md`) \| …), attempts, next_attempt_at, delivered_at |
| `mutation_results` | The result of every submitted mutation, kept 90 days, so a resent mutation returns its original result (see `specs/mutations/README.md`, Idempotency) | client_mutation_id (primary key, unique in the workspace; a different actor reusing it gets `mutation.id_conflict`), actor_id, name, version, status, seq, proposal_id, reason_key (set exactly when rejected), detail, http_status, current_values (JSONB, for conflicts), created_at |
| `webhook_subscriptions` | App webhook subscriptions, while the app is installed and its manifest declares a webhook | app_actor_id, url (resolved against the manifest's base_url), event_types, enabled, disabled_reason (`gone` \| `failing`), failing_since |
| `embeddings` | Item vectors for `findSimilarItems` (`specs/model-providers.md`) | item_id (primary key; deleted with the item), model, dimensions, vector (`real[]`, unit length), content_hash (SHA-256 of the model and the embedded text), item_version (the item version it is current for), created_at, updated_at |
| `model_providers` | BYO LLM config, one row per role | id, role (`chat` \| `embeddings`, unique), kind (`openai_compatible` \| `anthropic`), base_url, model, dimensions, api_key_ref (the key sealed with `MB_SECRET_KEY`, or null), created_by, created_at, updated_by, updated_at |

## Constraints and deletes

The schema enforces these, and the code relies on them:

- `actors.account_id` is unique, and set only when `kind` is `human`. A human without an account is a person brought in by an import (`specs/export.md`) and is always `disabled`.
- `projects.key` matches `^[A-Z][A-Z0-9]{1,9}$` and is unique. `items.title` is 1–500 characters. A custom status `name` is 1–100 characters and a label `name` at most 50; label names are unique per project ignoring case.
- `cycles.ends_on >= starts_on` and `items.due_on >= start_on` when both are set. `items.estimate` is 0–1000. An item is never its own parent, and a link never joins an item to itself.
- An item's status, cycle and release belong to the item's project (composite foreign keys on `(project_id, status_id)`, `(project_id, cycle_id)` and `(project_id, release_id)`). `releases.target_on >= starts_on` when both are set, and a release `name` is 1–100 characters.
- `events.on_behalf_of_actor_id` and `comments.on_behalf_of_actor_id` are always set: an actor acting for itself is its own principal. On `tokens`, `on_behalf_of_actor_id` and `client_id` may be null (see `specs/auth.md` for which tokens act for whom).
- `events` is append-only: the database refuses updates, deletes and truncation. Events refer to actors, so an actor row is never deleted; it is disabled instead.
- Deleting an item deletes its labels, links (both directions), comments, attachments, custom field values, `item_access` rows and the proposals about it. Deleting a label removes it from every item. Projects, teams, statuses, cycles, releases and actors still referenced elsewhere cannot be deleted: mutations move or clear those references first (for example `deleteStatus`, `deleteCycle` and `deleteRelease`).

## Rules

- `events.seq` is the only ordering clients and apps rely on. No consumer orders by timestamps.
- Issue sync with forges (GitHub, Forgejo) is an app, not part of the server. It keeps its mapping between items and remote issues in its own storage, works only through the public API, and shows the remote issue on an item through its own app-namespaced custom fields. Changes made on the forge come back as proposals (`createProposal`). The server has no table or endpoint for it.
- `items.body_md` and `comments.body_md` are CommonMark plus GFM tables and task lists. Raw HTML is stripped on write.
- `confidential = true` or `embargo_until > now()` hides an item from every actor without explicit access, as defined in `specs/permissions.md`. This is enforced in `store/` and covered by tests.
- Soft deletes are used only where the audit trail needs them.
- **Erasing a person** (GDPR Art. 17) deletes their control-plane rows: the account, its credentials, sessions and workspace memberships. In each workspace their `actors` row stays, because the append-only event log refers to it: its `display_name` is replaced by a fixed placeholder that clients show through a message key, and its `status` becomes `disabled`. The workspace records `actor.erased`, whose payload holds only the actor id. This works because events never copy a person's personal data: payloads refer to people by actor id, and names and email addresses are read from `actors` and the control plane when needed. A change that adds a payload field with personal data must also say how it is erased. Content a person wrote in a workspace (items, comments) belongs to that workspace and is removed by deleting it, not by erasure.
- Statuses belong to a project. A new project gets a copy of the default set, one status per category, named by the message keys `status.backlog`, `status.todo`, `status.in_progress`, `status.done` and `status.cancelled`, which it can rename, reorder and extend. Every project keeps at least one status in each category. Renaming a default status replaces its `name_key` with a custom `name`. An item's status must belong to the item's project, so `moveItem` to another project maps the status to the target project's first status in the same category. Anything that works across projects (filters, reports, agents, apps, issue sync) relies on `category`, never on a status id or name.
- An item's reference is its project's key, a hyphen and its number, such as `MDW-12`. Commits, branches, pull requests and agents use it to name an item, and `GET /v1/item-refs/{ref}` resolves it, matching the key case-insensitively. A project's key cannot change, so a reference keeps naming the same item while it stays in its project. Moving an item to another project gives it a new number and a new reference, and its old reference stops resolving.
- `priority` is a fixed scale, the same in every workspace: `0` none (the default), `1` urgent, `2` high, `3` medium, `4` low. It is not configurable. Clients show it through translated message keys. When sorting by priority, `0` sorts last. Workspaces that need other dimensions use labels or app-namespaced custom fields.
- `items.start_on` and `items.due_on` are calendar days without a time or time zone, like a cycle's `starts_on` and `ends_on`: "due on 12 March" means the same day for everyone. Clients compare them with the viewer's local date. Either may be set without the other. Timelines draw an item from its start day to its due day.
- `items.estimate` is a whole number in the project's own unit (points, ideal days, t-shirt sizes mapped to numbers). The server never converts or sums it across projects; charts sum it within what they show. Null means not estimated, which is different from `0`.
- `projects.features` lists the optional parts of a project that clients show: `cycles`, `releases` and `estimates`. A small project shows only what it uses, and the rest appears when it is turned on. Features never limit what the API accepts: an agent can still set an estimate on a project without `estimates`, and turning a feature off hides it without deleting anything. New projects get `["cycles"]` unless the creator says otherwise.
- A team groups projects and people inside a workspace; it is not a tenant. A project belongs to at most one team, and members of the team see its projects (specs/teams.md). A team with projects cannot be deleted.
- A release is a named delivery of one project: a version such as `1.4`, or a launch. An item is planned for at most one release (`items.release_id`). Cycles say *when* work happens; releases say *what ships together*, so an item can have both. A release is unreleased until `shipRelease` sets `released_at`; `reopenRelease` clears it. Moving an item to another project takes it out of its release, as it does for its cycle.
- `items.archived_at` is set while an item is archived (`archiveItem`, `unarchiveItem`) and null otherwise. Archiving puts an item away without deleting anything: it stays readable and changeable, and lists leave it out unless asked (`include_archived`).
- `items.rank` orders items within a project. It is a string compared byte by byte (a fractional index of base-62 digits `0-9A-Za-z`: a length-prefixed integer part such as `a0`, then an optional fraction that never ends in `0`; ties are ordered by `number`), so moving one item writes one row. Only the server computes ranks; clients may compute a provisional one for their optimistic effect, which the server's value replaces.
