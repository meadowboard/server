package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/meadowboard/server/internal/domain"
)

// PersonHeld reports whether the person, or someone acting for them, did
// anything in a project that is on hold.
func (tx *Tx) PersonHeld(ctx context.Context, actorID string) (bool, error) {
	var held bool
	err := tx.tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM erasure_holds h JOIN events e ON e.subject_project_id = h.project_id
		WHERE e.actor_id = $1 OR e.on_behalf_of_actor_id = $1)`, actorID).Scan(&held)
	if err != nil {
		return false, fmt.Errorf("store: person held: %w", err)
	}
	return held, nil
}

// personalRows delete what only the person could see (specs/erasure.md,
// Erasing a person).
var personalRows = []string{
	`DELETE FROM notifications WHERE recipient_actor_id = $1`,
	`DELETE FROM notification_preferences WHERE actor_id = $1`,
	`DELETE FROM notification_push_pauses WHERE actor_id = $1`,
	`DELETE FROM notification_quiet_hours WHERE actor_id = $1`,
	`DELETE FROM push_subscriptions WHERE actor_id = $1`,
	`DELETE FROM preferences WHERE actor_id = $1`,
	`DELETE FROM favorites WHERE actor_id = $1`,
	`DELETE FROM item_watches WHERE actor_id = $1`,
	`DELETE FROM project_follows WHERE actor_id = $1`,
	`DELETE FROM work_timers WHERE actor_id = $1`,
	`DELETE FROM views WHERE owner_actor_id = $1 AND NOT shared`,
}

// ErasePerson erases a former member's personal data from the workspace
// (specs/erasure.md, Erasing a person). email is their account's address,
// if it is known. The actor keeps its account id until UnlinkAccount,
// because the control plane still has to erase the account. The caller
// appends actor.erased in the same transaction, and then calls
// DiscardExportFiles.
func (tx *Tx) ErasePerson(ctx context.Context, actorID, email, placeholder string, at time.Time) error {
	rows, err := tx.tx.Query(ctx, `SELECT DISTINCT lower(email) FROM invitations WHERE accepted_actor_id = $1 UNION SELECT lower($2) WHERE $2 <> ''`, actorID, email)
	if err != nil {
		return fmt.Errorf("store: person's email addresses: %w", err)
	}
	emails, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return fmt.Errorf("store: person's email addresses: %w", err)
	}
	// The outbox may still hold an invitation email, which has nothing to
	// send once the invitation is gone.
	if _, err := tx.tx.Exec(ctx, `UPDATE outbox SET delivered_at = $2, next_attempt_at = NULL WHERE target = $3 AND delivered_at IS NULL
		AND event_seq IN (SELECT seq FROM events WHERE type = 'invitation.created' AND lower(payload->>'email') = ANY($1))`, emails, at, InvitationEmailTarget); err != nil {
		return fmt.Errorf("store: erase invitation emails: %w", err)
	}
	if err := tx.eraseEvents(ctx, domain.ErasePersonPayload, at, `(type = 'actor.created' AND subject_id = $1)
		OR (type = 'invitation.created' AND lower(payload->>'email') = ANY($2))
		OR (subject_kind = 'view' AND visibility_scope = '`+VisibilityPerson+`' AND audience_actor_id = $1)`, actorID, emails); err != nil {
		return err
	}
	if err := tx.eraseImportedEvents(ctx, domain.ErasePersonPayload, at, `(event->>'type' = 'actor.created' AND subject_id = $1)
		OR (event->>'type' = 'invitation.created' AND lower(event->'payload'->>'email') = ANY($2))`, actorID, emails); err != nil {
		return err
	}
	if _, err := tx.tx.Exec(ctx, `DELETE FROM invitations WHERE lower(email) = ANY($1)`, emails); err != nil {
		return fmt.Errorf("store: erase invitations: %w", err)
	}
	for _, query := range personalRows {
		if _, err := tx.tx.Exec(ctx, query, actorID); err != nil {
			return fmt.Errorf("store: erase personal rows: %w", err)
		}
	}
	if _, err := tx.tx.Exec(ctx, `UPDATE actors SET display_name = $2, erased = true, status = 'disabled', updated_at = $3, version = version + 1 WHERE id = $1`,
		actorID, placeholder, at); err != nil {
		return fmt.Errorf("store: erase actor: %w", err)
	}
	return nil
}

// UnlinkAccount removes an erased person's link to their account, once the
// control plane has erased it.
func (db *DB) UnlinkAccount(ctx context.Context, actorID string) error {
	if _, err := db.pool.Exec(ctx, `UPDATE actors SET account_id = NULL WHERE id = $1 AND erased`, actorID); err != nil {
		return fmt.Errorf("store: unlink account: %w", err)
	}
	return nil
}

// EraseAccount erases, in the control plane, what an account holds about a
// workspace its person was erased from, and the whole account when it
// belongs to no other workspace. Doing it twice is harmless.
func (db *DB) EraseAccount(ctx context.Context, workspaceID, accountID string) error {
	return db.InTx(ctx, func(tx *Tx) error {
		// The lock keeps the account from joining a workspace meanwhile.
		var email string
		err := tx.tx.QueryRow(ctx, `SELECT email::text FROM accounts WHERE id = $1 FOR UPDATE`, accountID).Scan(&email)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("store: erase account: %w", err)
		}
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`DELETE FROM sessions WHERE account_id = $1 AND workspace_id = $2`, []any{accountID, workspaceID}},
			{`DELETE FROM account_audit WHERE account_id = $1 AND workspace_id = $2`, []any{accountID, workspaceID}},
			{`DELETE FROM auth_challenges WHERE account_id = $1 AND workspace_id = $2`, []any{accountID, workspaceID}},
			{`DELETE FROM email_codes WHERE email = $1::citext AND workspace_id = $2`, []any{email, workspaceID}},
			{`DELETE FROM account_credentials WHERE account_id = $1 AND oidc_provider_id IN (SELECT id FROM oidc_providers WHERE workspace_id = $2)`, []any{accountID, workspaceID}},
			{`DELETE FROM email_codes WHERE email = $1::citext AND NOT EXISTS (SELECT 1 FROM workspace_members WHERE account_id = $2)`, []any{email, accountID}},
			{`DELETE FROM accounts WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM workspace_members WHERE account_id = $1)`, []any{accountID}},
		} {
			if _, err := tx.tx.Exec(ctx, q.sql, q.args...); err != nil {
				return fmt.Errorf("store: erase account: %w", err)
			}
		}
		return nil
	})
}
