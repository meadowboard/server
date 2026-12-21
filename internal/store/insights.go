package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/domain/insights"
)

// ErrTooManyItems is returned by InsightItems when more items match than
// it may return.
var ErrTooManyItems = errors.New("store: too many items")

// InsightItems returns the status histories of the items the viewer can
// see that match a parsed filter (specs/insights.md), or ErrTooManyItems
// when more than limit match. Items of archived projects are left out
// unless archived is true. Each status counts in its current category, or
// in the last category it had if it was deleted.
func (db *DB) InsightItems(ctx context.Context, v Viewer, f filter.Node, archived bool, limit int) ([]insights.Item, error) {
	q := newVisibility(v)
	where := []string{q.item("i", "p"), compile(q, f)}
	if !archived {
		where = append(where, "p.archived_at IS NULL")
	}
	rows, err := db.pool.Query(ctx, `SELECT i.id::text, i.created_at, i.estimate, i.status_id::text FROM items i JOIN projects p ON p.id = i.project_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY i.id LIMIT `+q.arg(limit+1), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: insight items: %w", err)
	}
	type row struct {
		id, status string
		item       insights.Item
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		err := r.Scan(&x.id, &x.item.CreatedAt, &x.item.Estimate, &x.status)
		return x, err
	})
	if err != nil {
		return nil, fmt.Errorf("store: insight items: %w", err)
	}
	if len(list) > limit {
		return nil, ErrTooManyItems
	}
	ids := make([]string, len(list))
	for i, x := range list {
		ids[i] = x.id
	}
	type change struct {
		at     time.Time
		status string
		kind   string
	}
	history := map[string][]change{}
	statuses := map[string]bool{}
	rows, err = db.pool.Query(ctx, `SELECT e.subject_id::text, e.occurred_at,
			CASE e.type WHEN 'item.created' THEN e.payload->'item'->>'status_id' ELSE e.payload->'changes'->'status_id'->>'to' END,
			coalesce(a.kind, '')
		FROM events e LEFT JOIN actors a ON a.id = e.actor_id WHERE e.subject_kind = 'item' AND e.subject_id = ANY($1::uuid[])
			AND (e.type = 'item.created' OR (e.type = 'item.updated' AND e.payload->'changes' ? 'status_id'))
		ORDER BY e.seq`, ids)
	if err != nil {
		return nil, fmt.Errorf("store: insight history: %w", err)
	}
	var id string
	var c change
	var status *string
	if _, err := pgx.ForEachRow(rows, []any{&id, &c.at, &status, &c.kind}, func() error {
		if status != nil {
			c.status = *status
			history[id] = append(history[id], c)
			statuses[c.status] = true
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("store: insight history: %w", err)
	}
	for _, x := range list {
		statuses[x.status] = true
	}
	categories, err := db.statusCategories(ctx, statuses)
	if err != nil {
		return nil, err
	}
	out := make([]insights.Item, 0, len(list))
	for _, x := range list {
		it := x.item
		for _, ch := range history[x.id] {
			cat, ok := categories[ch.status]
			if !ok {
				continue
			}
			at := ch.at
			if len(it.Transitions) == 0 || at.Before(it.CreatedAt) {
				at = it.CreatedAt
			}
			it.Transitions = append(it.Transitions, insights.Transition{At: at, Category: cat, ActorKind: ch.kind})
		}
		if len(it.Transitions) == 0 {
			// No recorded history: the item has been in its status since
			// it was created.
			it.Transitions = []insights.Transition{{At: it.CreatedAt, Category: categories[x.status]}}
		}
		out = append(out, it)
	}
	return out, nil
}

// statusCategories returns the category of each status: the current one,
// or for a deleted status the last one its events recorded.
func (db *DB) statusCategories(ctx context.Context, ids map[string]bool) (map[string]string, error) {
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	out := map[string]string{}
	rows, err := db.pool.Query(ctx, `SELECT id::text, category FROM statuses WHERE id = ANY($1::uuid[])
		UNION ALL
		(SELECT DISTINCT ON (subject_id) subject_id::text, coalesce(payload->'changes'->'category'->>'to', payload->'status'->>'category')
		FROM events WHERE subject_kind = 'status' AND subject_id = ANY($1::uuid[])
			AND NOT EXISTS (SELECT 1 FROM statuses s WHERE s.id = events.subject_id)
			AND (type = 'status.created' OR (type = 'status.updated' AND payload->'changes' ? 'category'))
		ORDER BY subject_id, seq DESC)`, list)
	if err != nil {
		return nil, fmt.Errorf("store: status categories: %w", err)
	}
	var id string
	var cat *string
	if _, err := pgx.ForEachRow(rows, []any{&id, &cat}, func() error {
		if cat != nil {
			out[id] = *cat
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("store: status categories: %w", err)
	}
	return out, nil
}
