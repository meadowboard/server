package store

import (
	"context"
	"fmt"
	"time"
)

// pruneBatch is how many rows one delete statement removes, so pruning
// never holds long locks.
const pruneBatch = 5000

// PruneResult counts the rows Prune deleted.
type PruneResult struct {
	MutationResults int64
	Notifications   int64
	OAuthRequests   int64
	OAuthClients    int64
	// UsedRefreshTokens are replaced refresh tokens kept to detect reuse.
	UsedRefreshTokens int64
	// ExportFiles are export documents past their expiry.
	ExportFiles int64
	// HeldSubmissions are held submissions past their expiry
	// (specs/requests.md, Held submissions).
	HeldSubmissions int64
	// ContactSignIns are contacts' sign-in codes and sessions a day after
	// they expired (specs/support-pages.md).
	ContactSignIns int64
}

// Prune deletes what is kept only for a limited time
// (specs/operations.md, Retention): mutation results and notifications
// created before the given times.
func (db *DB) Prune(ctx context.Context, mutationResultsBefore, notificationsBefore time.Time) (PruneResult, error) {
	var res PruneResult
	for _, step := range []struct {
		table  string
		before time.Time
		count  *int64
	}{
		{"mutation_results", mutationResultsBefore, &res.MutationResults},
		{"notifications", notificationsBefore, &res.Notifications},
	} {
		key := "id"
		if step.table == "mutation_results" {
			key = "client_mutation_id"
		}
		for {
			tag, err := db.pool.Exec(ctx, `DELETE FROM `+step.table+` WHERE `+key+` IN (
				SELECT `+key+` FROM `+step.table+` WHERE created_at < $1 LIMIT `+fmt.Sprint(pruneBatch)+`)`, step.before)
			if err != nil {
				return res, fmt.Errorf("store: prune %s: %w", step.table, err)
			}
			*step.count += tag.RowsAffected()
			if tag.RowsAffected() < pruneBatch {
				break
			}
		}
	}
	return res, nil
}
