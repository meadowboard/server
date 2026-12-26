package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
)

// The filter conformance vectors (specs/filters/conformance) run against
// Postgres, the server's only evaluator of filters.

type filterFixture struct {
	Today, Now, Me string
	Teams          []struct{ ID string }
	Projects       []struct {
		ID       string
		TeamID   *string `json:"team_id"`
		Archived bool
	}
	Statuses []struct {
		ID        string
		ProjectID string `json:"project_id"`
		Category  string
	}
	Labels   []fixtureChild
	Cycles   []fixtureChild
	Releases []fixtureChild
	Actors   []string
	Items    []fixtureItem
}

// fixtureChild is a label, cycle or release of the filter fixture.
type fixtureChild struct {
	ID        string
	ProjectID string `json:"project_id"`
}

// fixtureItem is an item of the filter fixture.
type fixtureItem struct {
	ID           string
	ProjectID    string `json:"project_id"`
	Number       int
	Rank         string
	StatusID     string `json:"status_id"`
	Priority     int
	Assignee     *string  `json:"assignee_actor_id"`
	CreatedBy    string   `json:"created_by"`
	LabelIDs     []string `json:"label_ids"`
	CycleID      *string  `json:"cycle_id"`
	ReleaseID    *string  `json:"release_id"`
	ParentItemID *string  `json:"parent_item_id"`
	StartOn      *string  `json:"start_on"`
	DueOn        *string  `json:"due_on"`
	Estimate     *int
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	// StatusChangedAt is null for an item written before it was recorded.
	StatusChangedAt *time.Time `json:"status_changed_at"`
	Confidential    bool
	CustomFields    map[string]map[string]json.RawMessage `json:"custom_fields"`
}

type filterCase struct {
	Name            string
	Filter          json.RawMessage
	OrderBy         *struct{ Field, Direction string } `json:"order_by"`
	IncludeArchived bool                               `json:"include_archived"`
	Expect          []string
	ExpectOrdered   []string `json:"expect_ordered"`
	Invalid         *string
}

const conformanceDir = "../../specs/filters/conformance"

func loadFilterFixture(t *testing.T, db *DB) filterFixture {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(conformanceDir, "fixture.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f filterFixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, a := range f.Actors {
		exec(`INSERT INTO actors (id, kind, account_id, display_name, status, created_at, updated_at) VALUES ($1, 'human', $1, 'x', 'active', $2, $2)`, a, testTime)
	}
	for i, tm := range f.Teams {
		exec(`INSERT INTO teams (id, key, name, created_at, updated_at) VALUES ($1, $2, 'x', $3, $3)`, tm.ID, "T"+string(rune('A'+i)), testTime)
	}
	for i, p := range f.Projects {
		var archived *time.Time
		if p.Archived {
			archived = &testTime
		}
		exec(`INSERT INTO projects (id, key, name, visibility, team_id, archived_at, created_at, updated_at) VALUES ($1, $2, 'x', 'workspace', $3, $4, $5, $5)`,
			p.ID, "P"+string(rune('A'+i)), p.TeamID, archived, testTime)
	}
	for i, s := range f.Statuses {
		exec(`INSERT INTO statuses (id, project_id, name, category, position, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $6)`,
			s.ID, s.ProjectID, s.ID, s.Category, i, testTime)
	}
	for _, l := range f.Labels {
		exec(`INSERT INTO labels (id, project_id, name, color_token, created_at, updated_at) VALUES ($1, $2, $4, 'gray', $3, $3)`, l.ID, l.ProjectID, testTime, l.ID)
	}
	for _, c := range f.Cycles {
		exec(`INSERT INTO cycles (id, project_id, name, starts_on, ends_on, created_at, updated_at) VALUES ($1, $2, 'x', '2026-12-01', '2026-12-14', $3, $3)`, c.ID, c.ProjectID, testTime)
	}
	for _, r := range f.Releases {
		exec(`INSERT INTO releases (id, project_id, name, created_at, updated_at) VALUES ($1, $2, $4, $3, $3)`, r.ID, r.ProjectID, testTime, r.ID)
	}
	// Parents first: an item's parent must exist.
	items := slices.Clone(f.Items)
	slices.SortStableFunc(items, func(a, b fixtureItem) int {
		return boolInt(a.ParentItemID != nil) - boolInt(b.ParentItemID != nil)
	})
	for _, it := range items {
		exec(`INSERT INTO items (id, project_id, number, title, status_id, priority, assignee_actor_id, cycle_id, release_id, parent_item_id,
				start_on, due_on, estimate, rank, confidential, created_by, created_at, updated_at, status_changed_at)
			VALUES ($1, $2, $3, 'x', $4, $5, $6, $7, $8, $9, $10::date, $11::date, $12, $13, $14, $15, $16, $17, $18)`,
			it.ID, it.ProjectID, it.Number, it.StatusID, it.Priority, it.Assignee, it.CycleID, it.ReleaseID, it.ParentItemID,
			it.StartOn, it.DueOn, it.Estimate, it.Rank, it.Confidential, it.CreatedBy, it.CreatedAt, it.UpdatedAt, it.StatusChangedAt)
		for _, l := range it.LabelIDs {
			exec(`INSERT INTO item_labels (item_id, label_id, created_at) VALUES ($1, $2, $3)`, it.ID, l, testTime)
		}
		for namespace, values := range it.CustomFields {
			for key, v := range values {
				exec(`INSERT INTO custom_field_values (item_id, namespace, key, value, updated_at) VALUES ($1, $2, $3, $4, $5)`, it.ID, namespace, key, []byte(v), testTime)
			}
		}
	}
	return f
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestFilters_Conformance(t *testing.T) {
	db := migratedWorkspace(t)
	f := loadFilterFixture(t, db)
	today, _ := time.Parse(time.DateOnly, f.Today)
	now, _ := time.Parse(time.RFC3339, f.Now)
	moment := filter.Moment{Today: today, Now: now, Me: f.Me}
	viewer := Viewer{ActorID: f.Me, PrincipalID: f.Me, Role: "owner", AllScopes: true, Now: now}

	files, _ := filepath.Glob(filepath.Join(conformanceDir, "*.json"))
	ran := 0
	for _, file := range files {
		if strings.HasSuffix(file, "fixture.json") || strings.HasSuffix(file, ".schema.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			t.Fatal(err)
		}
		var vector struct{ Cases []filterCase }
		if err := json.Unmarshal(raw, &vector); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for _, c := range vector.Cases {
			ran++
			t.Run(strings.TrimSuffix(filepath.Base(file), ".json")+"/"+c.Name, func(t *testing.T) {
				if c.Invalid != nil && *c.Invalid == "/order_by" {
					if _, ok := filter.ParseOrder(c.OrderBy.Field, c.OrderBy.Direction); ok {
						t.Fatalf("ParseOrder(%q) accepted an invalid order", c.OrderBy.Field)
					}
					return
				}
				node, err := filter.Parse(c.Filter, moment)
				if c.Invalid != nil {
					var fe *filter.Error
					if !errors.As(err, &fe) || fe.Pointer != *c.Invalid {
						t.Fatalf("Parse = %v, want invalid at %q", err, *c.Invalid)
					}
					return
				}
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				order, ok := filter.ParseOrder("", "")
				if c.OrderBy != nil {
					order, ok = filter.ParseOrder(c.OrderBy.Field, c.OrderBy.Direction)
				}
				if !ok {
					t.Fatalf("bad order %+v", c.OrderBy)
				}
				// Page through one and two at a time, to test cursors as well;
				// every page size must give the same answer.
				var got []string
				for _, size := range []int{1, 2, 100} {
					var page []string
					var after *QueryCursor
					for range 100 {
						items, keys, err := db.QueryItems(context.Background(), viewer, node, order, c.IncludeArchived, after, size)
						if err != nil {
							t.Fatal(err)
						}
						for _, it := range items {
							page = append(page, it.ID)
						}
						if len(items) < size {
							break
						}
						after = &QueryCursor{Value: keys[len(keys)-1], ID: items[len(items)-1].ID}
					}
					if got != nil && !slices.Equal(page, got) {
						t.Fatalf("paged %d at a time: %v, but %v otherwise", size, page, got)
					}
					got = page
				}
				if c.ExpectOrdered != nil {
					if !slices.Equal(got, c.ExpectOrdered) {
						t.Fatalf("got %v, want %v", got, c.ExpectOrdered)
					}
					return
				}
				got = append([]string{}, got...)
				want := append([]string{}, c.Expect...)
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
			})
		}
	}
	if ran < 50 {
		t.Fatalf("ran %d cases; the vectors were not found", ran)
	}
}
