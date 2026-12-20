package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Fixtures for the permission tests. See specs/permissions.md.
const (
	permAdmin  = "0193a5e0-0000-7000-8000-0000000e0001"
	permMember = "0193a5e0-0000-7000-8000-0000000e0002"
	permOther  = "0193a5e0-0000-7000-8000-0000000e0003" // a member of the private project
	permGuest  = "0193a5e0-0000-7000-8000-0000000e0004"
	permAgent  = "0193a5e0-0000-7000-8000-0000000e0005" // owned by permMember

	permPublic    = "0193a5e0-0000-7000-8000-0000000e0101"
	permWorkspace = "0193a5e0-0000-7000-8000-0000000e0102"
	permPrivate   = "0193a5e0-0000-7000-8000-0000000e0103"
)

var permItems = map[string]string{
	"pub1": "0193a5e0-0000-7000-8000-0000000e0201", // public, plain
	"pub2": "0193a5e0-0000-7000-8000-0000000e0202", // public, confidential, created by the admin
	"ws1":  "0193a5e0-0000-7000-8000-0000000e0211", // workspace, plain
	"ws2":  "0193a5e0-0000-7000-8000-0000000e0212", // confidential, created by the admin
	"ws3":  "0193a5e0-0000-7000-8000-0000000e0213", // confidential, assigned to the member
	"ws4":  "0193a5e0-0000-7000-8000-0000000e0214", // embargoed for another hour
	"ws5":  "0193a5e0-0000-7000-8000-0000000e0215", // embargo already over
	"ws6":  "0193a5e0-0000-7000-8000-0000000e0216", // confidential, item_access for the other member
	"ws7":  "0193a5e0-0000-7000-8000-0000000e0217", // confidential, assigned to the agent
	"prv1": "0193a5e0-0000-7000-8000-0000000e0221", // private, plain
}

func permissionsDB(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := migratedWorkspace(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	for _, a := range []struct{ id, kind string }{{permAdmin, "human"}, {permMember, "human"}, {permOther, "human"}, {permGuest, "human"}, {permAgent, "agent"}} {
		var account any
		if a.kind == "human" {
			account = a.id // any UUID will do
		}
		exec(`INSERT INTO actors (id, kind, account_id, display_name, status, created_at, updated_at) VALUES ($1, $2, $3, 'x', 'active', $4, $4)`, a.id, a.kind, account, testTime)
	}
	statuses := map[string]string{}
	for i, p := range []struct{ id, key, vis string }{{permPublic, "PUB", "public"}, {permWorkspace, "WS", "workspace"}, {permPrivate, "PRV", "private"}} {
		status := "0193a5e0-0000-7000-8000-0000000e030" + string(rune('1'+i))
		statuses[p.id] = status
		exec(`INSERT INTO projects (id, key, name, visibility, created_at, updated_at) VALUES ($1, $2, $2, $3, $4, $4)`, p.id, p.key, p.vis, testTime)
		exec(`INSERT INTO statuses (id, project_id, name_key, category, position, created_at, updated_at) VALUES ($1, $2, 'status.todo', 'todo', 1, $3, $3)`, status, p.id, testTime)
	}
	exec(`INSERT INTO project_members (project_id, actor_id, added_by, created_at) VALUES ($1, $2, $3, $4), ($1, $5, $3, $4)`, permPrivate, permOther, permAdmin, testTime, permGuest)

	hourAfter, hourBefore := testTime.Add(time.Hour), testTime.Add(-time.Hour)
	for n, it := range []struct {
		name, project, createdBy string
		confidential             bool
		assignee                 any
		embargo                  any
	}{
		{"pub1", permPublic, permMember, false, nil, nil},
		{"pub2", permPublic, permAdmin, true, nil, nil},
		{"ws1", permWorkspace, permMember, false, nil, nil},
		{"ws2", permWorkspace, permAdmin, true, nil, nil},
		{"ws3", permWorkspace, permAdmin, true, permMember, nil},
		{"ws4", permWorkspace, permAdmin, false, nil, hourAfter},
		{"ws5", permWorkspace, permAdmin, false, nil, hourBefore},
		{"ws6", permWorkspace, permAdmin, true, nil, nil},
		{"ws7", permWorkspace, permAdmin, true, permAgent, nil},
		{"prv1", permPrivate, permOther, false, nil, nil},
	} {
		exec(`INSERT INTO items (id, project_id, number, title, status_id, rank, confidential, assignee_actor_id, embargo_until, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, 'a0', $6, $7, $8, $9, $10, $10)`,
			permItems[it.name], it.project, n+1, it.name, statuses[it.project], it.confidential, it.assignee, it.embargo, it.createdBy, testTime)
	}
	exec(`INSERT INTO item_access (item_id, actor_id, granted_by, created_at) VALUES ($1, $2, $3, $4)`, permItems["ws6"], permOther, permAdmin, testTime)
	return db
}

func session(actor, role string) Viewer {
	return Viewer{ActorID: actor, PrincipalID: actor, Role: role, AllScopes: true, Now: testTime}
}

var permViewers = []struct {
	name     string
	viewer   Viewer
	projects []string
	items    []string
}{
	{
		name: "admin session", viewer: session(permAdmin, "admin"),
		projects: []string{"PRV", "PUB", "WS"},
		items:    []string{"pub1", "pub2", "ws1", "ws2", "ws3", "ws4", "ws5", "ws6", "ws7", "prv1"},
	},
	{
		name: "admin token without confidential:read", viewer: Viewer{ActorID: permAdmin, Role: "admin", Scopes: []string{"items:read"}, Now: testTime},
		projects: []string{"PRV", "PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws5", "prv1"},
	},
	{
		name: "member session", viewer: session(permMember, "member"),
		projects: []string{"PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws3", "ws5"},
	},
	{
		name: "member of the private project", viewer: session(permOther, "member"),
		projects: []string{"PRV", "PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws5", "ws6", "prv1"},
	},
	{
		name: "guest", viewer: session(permGuest, "guest"),
		projects: []string{"PRV", "PUB"},
		items:    []string{"pub1", "prv1"},
	},
	{
		name: "agent without confidential:read", viewer: Viewer{ActorID: permAgent, PrincipalID: permMember, Role: "member", Scopes: []string{"items:read"}, Now: testTime},
		projects: []string{"PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws5"},
	},
	{
		name: "agent with confidential:read", viewer: Viewer{ActorID: permAgent, PrincipalID: permMember, Role: "member", Scopes: []string{"items:read", "confidential:read"}, Now: testTime},
		projects: []string{"PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws3", "ws5", "ws7"},
	},
	{
		name: "member after the embargo ends", viewer: Viewer{ActorID: permMember, Role: "member", AllScopes: true, Now: testTime.Add(time.Hour)},
		projects: []string{"PUB", "WS"},
		items:    []string{"pub1", "ws1", "ws3", "ws4", "ws5"},
	},
	{
		name: "no actor", viewer: Viewer{Role: "admin", AllScopes: true, Now: testTime},
	},
}

func TestPermissions_Projects(t *testing.T) {
	ctx := context.Background()
	db := permissionsDB(t)
	for _, tt := range permViewers {
		t.Run(tt.name, func(t *testing.T) {
			list, err := db.ListProjects(ctx, tt.viewer, "", true, "", "", 100)
			if err != nil {
				t.Fatal(err)
			}
			var keys []string
			for _, p := range list {
				keys = append(keys, p.Key)
			}
			if !slices.Equal(keys, tt.projects) {
				t.Fatalf("ListProjects = %v, want %v", keys, tt.projects)
			}
			for id, key := range map[string]string{permPublic: "PUB", permWorkspace: "WS", permPrivate: "PRV"} {
				_, err := db.GetProject(ctx, tt.viewer, id)
				if want := slices.Contains(tt.projects, key); want != (err == nil) {
					t.Fatalf("GetProject(%s) error = %v, want visible %v", key, err, want)
				}
				if err != nil && !errors.Is(err, ErrNotFound) {
					t.Fatalf("GetProject(%s) error = %v, want ErrNotFound", key, err)
				}
			}
		})
	}
}

func TestPermissions_Items(t *testing.T) {
	ctx := context.Background()
	db := permissionsDB(t)
	for _, tt := range permViewers {
		t.Run(tt.name, func(t *testing.T) {
			var listed []string
			for _, project := range []string{permPublic, permWorkspace, permPrivate} {
				items, err := db.ListItems(ctx, tt.viewer, project, ItemFilter{}, nil, 100)
				if err != nil {
					t.Fatal(err)
				}
				for _, it := range items {
					listed = append(listed, it.Title)
				}
			}
			slices.Sort(listed)
			want := slices.Sorted(slices.Values(tt.items))
			if !slices.Equal(listed, want) {
				t.Fatalf("ListItems = %v, want %v", listed, want)
			}
			for name, id := range permItems {
				_, err := db.GetItem(ctx, tt.viewer, id)
				if visible := slices.Contains(tt.items, name); visible != (err == nil) {
					t.Fatalf("GetItem(%s) error = %v, want visible %v", name, err, visible)
				}
				if err != nil && !errors.Is(err, ErrNotFound) {
					t.Fatalf("GetItem(%s) error = %v, want ErrNotFound", name, err)
				}
			}
		})
	}
}

func TestListItems_PagesInRankOrder(t *testing.T) {
	ctx := context.Background()
	db := workSchemaDB(t)
	for i, r := range []string{"a2", "a0", "a1", "a1"} {
		if _, err := db.pool.Exec(ctx, `INSERT INTO items (id, project_id, number, title, status_id, rank, created_by, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)`, "0193a5e0-0000-7000-8000-0000000e040"+string(rune('1'+i)), projectA, i+1, r, statusA, r, humanID, testTime); err != nil {
			t.Fatal(err)
		}
	}
	v := session(humanID, "member")
	var got []int
	var after *ItemCursor
	for {
		page, err := db.ListItems(ctx, v, projectA, ItemFilter{}, after, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		got = append(got, page[0].Number)
		after = &ItemCursor{Rank: page[0].Rank, Number: page[0].Number}
	}
	if want := []int{2, 3, 4, 1}; !slices.Equal(got, want) {
		t.Fatalf("numbers in order = %v, want %v", got, want)
	}
}

func TestPermissions_LinksAndAttachments(t *testing.T) {
	ctx := context.Background()
	db := permissionsDB(t)
	err := db.InTx(ctx, func(tx *Tx) error {
		for _, l := range []ItemLink{
			{FromItemID: permItems["ws1"], ToItemID: permItems["ws2"], Kind: "blocks"},
			{FromItemID: permItems["pub1"], ToItemID: permItems["ws1"], Kind: "relates"},
		} {
			if err := tx.InsertItemLink(ctx, l, testTime); err != nil {
				return err
			}
		}
		return tx.InsertAttachment(ctx, Attachment{ID: "0193a5e0-0000-7000-8000-0000000e0501", ItemID: permItems["ws2"], URL: "https://example.com/spec.pdf", Name: "spec.pdf", CreatedBy: permAdmin, CreatedAt: testTime})
	})
	if err != nil {
		t.Fatal(err)
	}
	links := func(v Viewer, item string) []string {
		t.Helper()
		ls, err := db.ListItemLinks(ctx, v, permItems[item])
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range ls {
			out = append(out, l.Kind)
		}
		return out
	}
	admin, member, guest := session(permAdmin, "admin"), session(permMember, "member"), session(permGuest, "guest")
	if got := links(admin, "ws1"); !slices.Equal(got, []string{"relates", "blocks"}) {
		t.Fatalf("admin links of ws1 = %v", got)
	}
	if got := links(member, "ws1"); !slices.Equal(got, []string{"relates"}) {
		t.Fatalf("member links of ws1 = %v, want only the link to the public item", got)
	}
	if got := links(guest, "pub1"); len(got) != 0 {
		t.Fatalf("guest links of pub1 = %v, want none: the linked item is in a project the guest can't see", got)
	}
	for _, tt := range []struct {
		v    Viewer
		want int
	}{{admin, 1}, {member, 0}} {
		as, err := db.ListAttachments(ctx, tt.v, permItems["ws2"])
		if err != nil || len(as) != tt.want {
			t.Fatalf("ListAttachments(ws2) for %s = %d, %v; want %d", tt.v.Role, len(as), err, tt.want)
		}
	}
}

func TestListItems_Filters(t *testing.T) {
	ctx := context.Background()
	db := permissionsDB(t)
	v := session(permAdmin, "admin")
	const label, cycle, doneStatus = "0193a5e0-0000-7000-8000-0000000e0601", "0193a5e0-0000-7000-8000-0000000e0602", "0193a5e0-0000-7000-8000-0000000e0603"
	doneKey := "status.done"
	err := db.InTx(ctx, func(tx *Tx) error {
		if err := tx.InsertLabel(ctx, Label{ID: label, ProjectID: permWorkspace, Name: "Bug", ColorToken: "red"}, testTime); err != nil {
			return err
		}
		if err := tx.InsertCycle(ctx, Cycle{ID: cycle, ProjectID: permWorkspace, Name: "W1", StartsOn: testTime, EndsOn: testTime}, testTime); err != nil {
			return err
		}
		if err := tx.InsertStatus(ctx, Status{ID: doneStatus, ProjectID: permWorkspace, NameKey: &doneKey, Category: "done", Position: 2}, testTime); err != nil {
			return err
		}
		n, err := tx.TakeItemNumber(ctx, permWorkspace)
		if err != nil {
			return err
		}
		return tx.InsertItem(ctx, Item{ID: "0193a5e0-0000-7000-8000-0000000e0611", ProjectID: permWorkspace, Number: n, Title: "filtered", StatusID: doneStatus,
			AssigneeActorID: permMember, CycleID: cycle, Rank: "a5", LabelIDs: []string{label}, CreatedBy: permAdmin, CreatedAt: testTime})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []ItemFilter{{StatusID: doneStatus}, {StatusCategory: "done"}, {LabelID: label}, {CycleID: cycle}, {AssigneeID: permMember, LabelID: label}} {
		items, err := db.ListItems(ctx, v, permWorkspace, f, nil, 100)
		if err != nil || len(items) != 1 || items[0].Title != "filtered" || !slices.Equal(items[0].LabelIDs, []string{label}) {
			t.Fatalf("ListItems(%+v) = %+v, %v", f, items, err)
		}
	}
	// The assignee filter alone also matches ws3, which is assigned to the member.
	items, err := db.ListItems(ctx, v, permWorkspace, ItemFilter{AssigneeID: permMember}, nil, 100)
	if err != nil || len(items) != 2 {
		t.Fatalf("ListItems(assignee) = %d items, %v; want 2", len(items), err)
	}
}
