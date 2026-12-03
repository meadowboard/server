package store

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ItemSearch is a search over the items a viewer can see
// (specs/openapi/v1.yaml, searchItems). Words are already folded with the
// same rules as foldSQL: lower case, without accents.
type ItemSearch struct {
	Words          []string // every word must start a word in the title or body
	RefKey         string   // with RefNumber, an item reference to put first
	RefNumber      int
	ProjectID      string
	StatusCategory string
	AssigneeID     string
}

// SearchCursor is the position after which SearchItems continues.
type SearchCursor struct {
	Score     int
	UpdatedAt time.Time
	ID        string
}

// SearchHit is an item found by SearchItems, with its relevance.
type SearchHit struct {
	Item
	Score int
}

// foldSQL folds text the way search words are folded: decomposed, without
// combining diacritical marks, in lower case.
func foldSQL(expr string) string {
	return `lower(regexp_replace(normalize(` + expr + `, NFD), '[̀-ͯ]', '', 'g'))`
}

// SearchItems returns up to limit items the viewer can see that match s,
// most relevant first, then most recently updated, then by id. An item
// that holds the reference scores 2, one whose title holds every word 1,
// and any other match 0. Without words or a reference, every item that
// matches the filters is returned, scoring 0.
func (db *DB) SearchItems(ctx context.Context, v Viewer, s ItemSearch, after *SearchCursor, limit int) ([]SearchHit, error) {
	q := newVisibility(v)
	where := []string{q.item("i", "p")}
	if s.ProjectID != "" {
		where = append(where, "i.project_id = "+q.arg(s.ProjectID)+"::uuid")
	}
	if s.StatusCategory != "" {
		where = append(where, "EXISTS (SELECT 1 FROM statuses s WHERE s.id = i.status_id AND s.category = "+q.arg(s.StatusCategory)+")")
	}
	if s.AssigneeID != "" {
		where = append(where, "i.assignee_actor_id = "+q.arg(s.AssigneeID)+"::uuid")
	}
	title, body := foldSQL("i.title"), foldSQL("i.body_md")
	var inTitle, inEither []string
	for _, w := range s.Words {
		pattern := q.arg(`(^|[^[:alnum:]])` + regexp.QuoteMeta(w))
		inTitle = append(inTitle, title+" ~ "+pattern)
		inEither = append(inEither, "("+title+" ~ "+pattern+" OR "+body+" ~ "+pattern+")")
	}
	ref := "false"
	if s.RefKey != "" {
		ref = "(p.key = upper(" + q.arg(s.RefKey) + ") AND i.number = " + q.arg(s.RefNumber) + ")"
	}
	score := "0::int" // not a bare 0, which ORDER BY reads as a column number
	if len(s.Words) > 0 {
		score = `(CASE WHEN ` + ref + ` THEN 2 WHEN ` + strings.Join(inTitle, " AND ") + ` THEN 1 ELSE 0 END)`
		where = append(where, "("+ref+" OR ("+strings.Join(inEither, " AND ")+"))")
	}
	if after != nil {
		where = append(where, "("+score+", i.updated_at, i.id) < ("+q.arg(after.Score)+"::int, "+q.arg(after.UpdatedAt)+"::timestamptz, "+q.arg(after.ID)+"::uuid)")
	}
	rows, err := db.pool.Query(ctx, `SELECT `+itemColumns+`, `+score+` FROM items i JOIN projects p ON p.id = i.project_id
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY `+score+` DESC, i.updated_at DESC, i.id DESC LIMIT `+q.arg(limit), q.args...)
	if err != nil {
		return nil, fmt.Errorf("store: search items: %w", err)
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		var h SearchHit
		if h.Item, err = scanItem(withExtra{rows, []any{&h.Score}}); err != nil {
			return nil, fmt.Errorf("store: search items: %w", err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: search items: %w", err)
	}
	return out, nil
}

// withExtra scans a row whose last columns are extra, after the ones the
// wrapped scanner reads.
type withExtra struct {
	row   pgx.Row
	extra []any
}

func (w withExtra) Scan(dest ...any) error { return w.row.Scan(append(dest, w.extra...)...) }
