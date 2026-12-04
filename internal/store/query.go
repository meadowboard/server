package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
)

// QueryCursor is the position after which QueryItems continues: the sort
// value of the last item, as text (nil when it had none), and its id.
type QueryCursor struct {
	Value *string
	ID    string
}

// QueryItems returns up to limit items the viewer can see that match a
// parsed filter (specs/filters.md), in order, after the cursor (nil for
// the start). Items of archived projects are left out unless archived is
// true. Each item comes with its sort value, for the next cursor.
func (db *DB) QueryItems(ctx context.Context, v Viewer, f filter.Node, o filter.Order, archived bool, after *QueryCursor, limit int) ([]Item, []*string, error) {
	q := newVisibility(v)
	sortExpr := orderExpr(o.Field)
	where := []string{q.item("i", "p"), compile(q, f)}
	if !archived {
		where = append(where, "p.archived_at IS NULL")
	}
	if after != nil {
		cmp, typ := ">", orderType(o.Field)
		if o.Desc {
			cmp = "<"
		}
		id := q.arg(after.ID) + "::uuid"
		if after.Value == nil {
			where = append(where, "("+sortExpr+" IS NULL AND i.id > "+id+")")
		} else {
			val := q.arg(*after.Value) + "::" + typ
			if o.Field == "rank" {
				val += ` COLLATE "C"`
			}
			where = append(where, "("+sortExpr+" "+cmp+" "+val+" OR ("+sortExpr+" = "+val+" AND i.id > "+id+") OR "+sortExpr+" IS NULL)")
		}
	}
	dir := "ASC"
	if o.Desc {
		dir = "DESC"
	}
	rows, err := db.pool.Query(ctx, `SELECT `+itemColumns+`, (`+sortExpr+`)::text FROM items i JOIN projects p ON p.id = i.project_id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY `+sortExpr+` `+dir+` NULLS LAST, i.id LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, nil, fmt.Errorf("store: query items: %w", err)
	}
	defer rows.Close()
	var items []Item
	var keys []*string
	for rows.Next() {
		var it Item
		var key *string
		if err := rows.Scan(append(it.scanTargets(), &key)...); err != nil {
			return nil, nil, fmt.Errorf("store: query items: %w", err)
		}
		items, keys = append(items, it), append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("store: query items: %w", err)
	}
	return items, keys, nil
}

func orderExpr(field string) string {
	switch field {
	case "priority":
		return "nullif(i.priority, 0)"
	case "due_on", "start_on", "estimate", "created_at", "updated_at", "number":
		return "i." + field
	}
	return `i.rank COLLATE "C"`
}

func orderType(field string) string {
	switch field {
	case "priority", "estimate", "number":
		return "integer"
	case "due_on", "start_on":
		return "date"
	case "created_at", "updated_at":
		return "timestamptz"
	}
	return "text"
}

// columns of the item fields that filters compare with in and not_in.
var idColumns = map[string]string{
	"project":    "i.project_id",
	"team":       "p.team_id",
	"status":     "i.status_id",
	"assignee":   "i.assignee_actor_id",
	"created_by": "i.created_by",
	"cycle":      "i.cycle_id",
	"release":    "i.release_id",
	"parent":     "i.parent_item_id",
}

// compile returns a predicate for items i of projects p that is true
// exactly when the filter matches. It is never NULL.
func compile(q *visibility, n filter.Node) string {
	switch n.Kind {
	case filter.All, filter.Any:
		list, op, empty := n.All, " AND ", "true"
		if n.Kind == filter.Any {
			list, op, empty = n.Any, " OR ", "false"
		}
		if len(list) == 0 {
			return empty
		}
		parts := make([]string, len(list))
		for i, c := range list {
			parts[i] = compile(q, c)
		}
		return "(" + strings.Join(parts, op) + ")"
	case filter.Not:
		return "(NOT " + compile(q, *n.Not) + ")"
	}
	return "coalesce(" + condition(q, n) + ", false)"
}

func condition(q *visibility, n filter.Node) string {
	if col, ok := idColumns[n.Field]; ok {
		in := "(" + col + " = ANY(" + q.arg(nonNilIDs(n.IDs)) + "::uuid[])"
		if n.Null {
			in += " OR " + col + " IS NULL"
		}
		in += ")"
		if n.Op == "not_in" {
			return "(NOT coalesce(" + in + ", false))"
		}
		return in
	}
	switch n.Field {
	case "status_category":
		in := "EXISTS (SELECT 1 FROM statuses s WHERE s.id = i.status_id AND s.category = ANY(" + q.arg(nonNilIDs(n.IDs)) + "::text[]))"
		if n.Op == "not_in" {
			return "(NOT " + in + ")"
		}
		return in
	case "priority":
		in := "i.priority = ANY(" + q.arg(n.Ints) + "::integer[])"
		if n.Op == "not_in" {
			return "(NOT " + in + ")"
		}
		return in
	case "label":
		labels := q.arg(nonNilIDs(n.IDs)) + "::uuid[]"
		switch n.Op {
		case "has_all":
			return "((SELECT count(DISTINCT il.label_id) FROM item_labels il WHERE il.item_id = i.id AND il.label_id = ANY(" + labels + ")) = cardinality(" + labels + "))"
		case "has_none":
			return "(NOT EXISTS (SELECT 1 FROM item_labels il WHERE il.item_id = i.id AND il.label_id = ANY(" + labels + ")))"
		}
		return "EXISTS (SELECT 1 FROM item_labels il WHERE il.item_id = i.id AND il.label_id = ANY(" + labels + "))"
	case "start_on", "due_on":
		return compare("i."+n.Field, n.Op, func() string { return q.arg(n.Date.Format(time.DateOnly)) + "::date" })
	case "estimate":
		return compare("i.estimate", n.Op, func() string { return q.arg(n.Int) + "::integer" })
	case "created_at", "updated_at":
		return compare("i."+n.Field, n.Op, func() string { return q.arg(n.Instant) + "::timestamptz" })
	case "confidential":
		return "i.confidential = " + q.arg(n.Bool) + "::boolean"
	}
	return "false"
}

var comparisons = map[string]string{
	"before": "<", "on_or_before": "<=", "after": ">", "on_or_after": ">=",
	"eq": "=", "lt": "<", "lte": "<=", "gt": ">", "gte": ">=",
}

func compare(col, op string, value func() string) string {
	switch op {
	case "is_set":
		return col + " IS NOT NULL"
	case "is_not_set":
		return col + " IS NULL"
	}
	return col + " " + comparisons[op] + " " + value()
}

func nonNilIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}
