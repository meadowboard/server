package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
)

// QueryCursor is the position after which QueryItems continues: the sort
// key of the last item, as text (nil when it had none), and its id.
type QueryCursor struct {
	Value *string
	ID    string
}

// ErrBadCursor means a cursor's sort key doesn't fit the order.
var ErrBadCursor = errors.New("store: cursor does not fit the order")

// QueryItems returns up to limit items the viewer can see that match a
// parsed filter (specs/filters.md), in order, after the cursor (nil for
// the start). Archived items and the items of archived projects are left
// out unless archived is true. Each item comes with its sort key, for the next cursor.
func (db *DB) QueryItems(ctx context.Context, v Viewer, f filter.Node, o filter.Order, archived bool, after *QueryCursor, limit int) ([]Item, []*string, error) {
	q := newVisibility(v)
	key := sortKeyOf(q, o)
	where := []string{q.item("i", "p"), compile(q, f)}
	if !archived {
		where = append(where, "p.archived_at IS NULL", "i.archived_at IS NULL")
	}
	if after != nil {
		id := q.arg(after.ID) + "::uuid"
		if after.Value == nil {
			where = append(where, "("+key.cols[0]+" IS NULL AND i.id > "+id+")")
		} else {
			parts := []string{*after.Value}
			if len(key.cols) > 1 {
				parts = strings.SplitN(*after.Value, "|", len(key.cols))
				if len(parts) != len(key.cols) {
					return nil, nil, ErrBadCursor
				}
			}
			vals := make([]string, len(parts))
			for i, part := range parts {
				vals[i] = q.arg(part) + "::" + key.casts[i]
			}
			cmp := ">"
			if o.Desc {
				cmp = "<"
			}
			lhs, rhs := "("+strings.Join(key.cols, ", ")+")", "("+strings.Join(vals, ", ")+")"
			where = append(where, "("+lhs+" "+cmp+" "+rhs+" OR ("+lhs+" = "+rhs+" AND i.id > "+id+") OR "+key.cols[0]+" IS NULL)")
		}
	}
	dir := "ASC"
	if o.Desc {
		dir = "DESC"
	}
	orderBy := make([]string, len(key.cols))
	for i, col := range key.cols {
		orderBy[i] = col + " " + dir
	}
	orderBy[0] += " NULLS LAST"
	rows, err := db.pool.Query(ctx, `SELECT `+itemColumns+`, `+key.text+` FROM items i JOIN projects p ON p.id = i.project_id`+key.join+`
		WHERE `+strings.Join(where, " AND ")+` ORDER BY `+strings.Join(orderBy, ", ")+`, i.id LIMIT `+q.arg(limit), q.args...)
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

// sortKey is how QueryItems orders: the columns it sorts by, each with
// the cast of its cursor value, the join they need, and the key as text
// for the cursor (NULL when the first column is).
type sortKey struct {
	join  string
	cols  []string
	casts []string
	text  string
}

const asciiUpper, asciiLower = "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "abcdefghijklmnopqrstuvwxyz"

func sortKeyOf(q *visibility, o filter.Order) sortKey {
	key, custom := o.CustomKey()
	if !custom {
		expr, cast := orderExpr(o.Field), orderType(o.Field)
		if o.Field == "rank" {
			cast += ` COLLATE "C"`
		}
		return sortKey{cols: []string{expr}, casts: []string{cast}, text: "(" + expr + ")::text"}
	}
	// A custom field orders by the class of its value, then within the
	// class (specs/filters.md, Order): numbers by value, strings by text
	// with ASCII letters folded, booleans false first, anything else equal.
	v, typ := "ocf.value", "jsonb_typeof(ocf.value)"
	class := "(CASE WHEN " + v + " IS NULL OR " + typ + " = 'null' THEN NULL WHEN " + typ + " = 'number' THEN 1 WHEN " + typ + " = 'string' THEN 2 WHEN " + typ + " = 'boolean' THEN 3 ELSE 4 END)"
	num := "(CASE " + typ + " WHEN 'number' THEN (" + v + " #>> '{}')::float8 WHEN 'boolean' THEN (CASE WHEN " + v + " = 'true'::jsonb THEN 1 ELSE 0 END)::float8 ELSE 0::float8 END)"
	text := "(CASE WHEN " + typ + " = 'string' THEN translate(" + v + " #>> '{}', '" + asciiUpper + "', '" + asciiLower + "') ELSE '' END COLLATE \"C\")"
	return sortKey{
		join:  " LEFT JOIN custom_field_values ocf ON ocf.item_id = i.id AND ocf.namespace = 'workspace' AND ocf.key = " + q.arg(key),
		cols:  []string{class, num, text},
		casts: []string{"integer", "float8", `text COLLATE "C"`},
		text:  "(CASE WHEN " + class + " IS NULL THEN NULL ELSE " + class + "::text || '|' || " + num + "::text || '|' || " + text + " END)",
	}
}

// statusChangedAtColumn is when an item entered its status; items written
// before the column existed count from their creation.
const statusChangedAtColumn = "coalesce(i.status_changed_at, i.created_at)"

func orderExpr(field string) string {
	switch field {
	case "priority":
		return "nullif(i.priority, 0)"
	case "due_on", "start_on", "estimate", "created_at", "updated_at", "number":
		return "i." + field
	case "status_changed_at":
		return statusChangedAtColumn
	}
	return `i.rank COLLATE "C"`
}

func orderType(field string) string {
	switch field {
	case "priority", "estimate", "number":
		return "integer"
	case "due_on", "start_on":
		return "date"
	case "created_at", "updated_at", "status_changed_at":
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
	if n.Key != "" {
		return customCondition(q, n)
	}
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
	case "status_changed_at":
		return compare(statusChangedAtColumn, n.Op, func() string { return q.arg(n.Instant) + "::timestamptz" })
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

// customCondition compiles a field:<key> condition over the item's value
// in the workspace namespace (specs/filters.md, Custom fields). Each
// operator matches only values of the JSON type it compares.
func customCondition(q *visibility, n filter.Node) string {
	key := n.Key
	value := func(pred string) string {
		return "EXISTS (SELECT 1 FROM custom_field_values cf WHERE cf.item_id = i.id AND cf.namespace = 'workspace' AND cf.key = " + q.arg(key) + " AND " + pred + ")"
	}
	elements := "jsonb_array_elements_text(CASE WHEN jsonb_typeof(cf.value) = 'array' THEN cf.value ELSE '[]'::jsonb END) e"
	text := "(cf.value #>> '{}')"
	switch n.Op {
	case "is_set":
		return value("true")
	case "is_not_set":
		return "(NOT " + value("true") + ")"
	case "in", "not_in":
		in := value("jsonb_typeof(cf.value) = 'string' AND lower(" + text + ") = ANY(" + q.arg(nonNilIDs(n.IDs)) + "::text[])")
		if n.Null {
			in = "(" + in + " OR NOT " + value("true") + ")"
		}
		if n.Op == "not_in" {
			return "(NOT " + in + ")"
		}
		return in
	case "has_any", "has_none":
		ids := q.arg(nonNilIDs(n.IDs)) + "::text[]"
		hasAny := "EXISTS (SELECT 1 FROM custom_field_values cf, " + elements + " WHERE cf.item_id = i.id AND cf.namespace = 'workspace' AND cf.key = " + q.arg(key) + " AND lower(e) = ANY(" + ids + "))"
		if n.Op == "has_none" {
			return "(NOT " + hasAny + ")"
		}
		return hasAny
	case "has_all":
		ids := q.arg(nonNilIDs(n.IDs)) + "::text[]"
		return "((SELECT count(DISTINCT lower(e)) FROM custom_field_values cf, " + elements + " WHERE cf.item_id = i.id AND cf.namespace = 'workspace' AND cf.key = " + q.arg(key) + " AND lower(e) = ANY(" + ids + ")) = cardinality(" + ids + "))"
	case "eq":
		return value("cf.value = " + q.arg(string(n.Scalar)) + "::jsonb")
	case "lt", "lte", "gt", "gte":
		// CASE, because AND doesn't keep the cast from running first.
		return value("CASE WHEN jsonb_typeof(cf.value) = 'number' THEN (cf.value)::numeric END " + comparisons[n.Op] + " " + q.arg(n.Num) + "::numeric")
	}
	// before, on_or_before, after, on_or_after: dates are YYYY-MM-DD
	// strings, which compare as text.
	return value("jsonb_typeof(cf.value) = 'string' AND " + text + " ~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' AND " + text + ` COLLATE "C" ` + comparisons[n.Op] + " " + q.arg(n.Date.Format(time.DateOnly)) + ` COLLATE "C"`)
}
