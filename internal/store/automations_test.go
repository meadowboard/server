package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
)

const (
	autoWorkspace = "0193a5e0-0000-7000-8000-0000000e0a01"
	autoPublic    = "0193a5e0-0000-7000-8000-0000000e0a02"
	autoPrivate   = "0193a5e0-0000-7000-8000-0000000e0a03"
)

func automationsDB(t *testing.T) *DB {
	t.Helper()
	db := permissionsDB(t)
	changed := "status"
	for _, a := range []Automation{
		{ID: autoWorkspace, Name: "Everywhere", Enabled: true, Trigger: AutomationTrigger{Event: "comment.created"}},
		{ID: autoPublic, ProjectID: ptr(permPublic), Name: "Public", Enabled: true,
			Trigger: AutomationTrigger{Event: "item.updated", Changed: &changed, Filter: json.RawMessage(`{"field":"status","op":"in","value":["@me"]}`)}},
		{ID: autoPrivate, ProjectID: ptr(permPrivate), Name: "Private", Enabled: false, Trigger: AutomationTrigger{Event: "item.created"}},
	} {
		a.Actions = json.RawMessage(`[{"name":"addLabel","version":1,"args":{"item_id":"@item","label_id":"x"}}]`)
		a.RunAsActorID = permAdmin
		if err := db.InTx(context.Background(), func(tx *Tx) error {
			_, err := tx.InsertAutomation(context.Background(), a, testTime)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func ptr[T any](v T) *T { return &v }

func TestAutomations_Visibility(t *testing.T) {
	db := automationsDB(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		viewer Viewer
		want   []string
	}{
		{"admin", session(permAdmin, "admin"), []string{autoWorkspace, autoPublic, autoPrivate}},
		{"member", session(permMember, "member"), []string{autoWorkspace, autoPublic}},
		{"member of the private project", session(permOther, "member"), []string{autoWorkspace, autoPublic, autoPrivate}},
		{"guest in the private project", session(permGuest, "guest"), []string{autoWorkspace, autoPublic, autoPrivate}},
	} {
		list, err := db.ListAutomations(ctx, tc.viewer)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range list {
			got = append(got, a.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s lists %v, want %v", tc.name, got, tc.want)
		}
		for _, id := range []string{autoWorkspace, autoPublic, autoPrivate} {
			err := db.InTx(ctx, func(tx *Tx) error {
				_, err := tx.LockAutomation(ctx, tc.viewer, id)
				return err
			})
			if visible := slices.Contains(tc.want, id); visible != (err == nil) || (!visible && !errors.Is(err, ErrNotFound)) {
				t.Errorf("%s locks %s: %v", tc.name, id, err)
			}
		}
	}
}

func TestAutomations_StoreRoundTrip(t *testing.T) {
	db := automationsDB(t)
	ctx := context.Background()
	admin := session(permAdmin, "admin")
	list, err := db.ListAutomations(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	pub := list[1]
	if pub.Trigger.Event != "item.updated" || pub.Trigger.Changed == nil || *pub.Trigger.Changed != "status" ||
		string(pub.Trigger.Filter) == "" || pub.Version != 1 || pub.RunAsActorID != permAdmin || pub.LastFailure != nil || pub.DisabledReason != nil {
		t.Fatalf("stored = %+v", pub)
	}
	if list[0].Trigger.Filter != nil || list[0].Trigger.Changed != nil {
		t.Fatalf("workspace automation trigger = %+v", list[0].Trigger)
	}

	err = db.InTx(ctx, func(tx *Tx) error {
		if n, err := tx.CountAutomations(ctx, ptr(permPublic)); err != nil || n != 1 {
			t.Errorf("count public = %d, %v", n, err)
		}
		if n, err := tx.CountAutomations(ctx, nil); err != nil || n != 1 {
			t.Errorf("count workspace = %d, %v", n, err)
		}
		a, err := tx.LockAutomation(ctx, admin, autoPublic)
		if err != nil {
			return err
		}
		a.Name, a.Enabled, a.RunAsActorID = "Renamed", false, permOther
		a.Trigger = AutomationTrigger{Event: "comment.created"}
		updated, err := tx.UpdateAutomation(ctx, a, testTime)
		if err != nil {
			return err
		}
		if updated.Name != "Renamed" || updated.Enabled || updated.Version != 2 || updated.RunAsActorID != permOther || updated.Trigger.Changed != nil {
			t.Errorf("updated = %+v", updated)
		}
		if err := tx.DeleteAutomation(ctx, autoPublic); err != nil {
			return err
		}
		if err := tx.DeleteAutomation(ctx, autoPublic); !errors.Is(err, ErrNotFound) {
			t.Errorf("second delete = %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// A changed field is only allowed with item.updated, and a failing
	// reason only while disabled.
	bad := Automation{ID: "0193a5e0-0000-7000-8000-0000000e0a09", Name: "Bad", Enabled: true, RunAsActorID: permAdmin,
		Trigger: AutomationTrigger{Event: "item.created", Changed: ptr("status")}, Actions: json.RawMessage(`[]`)}
	if err := db.InTx(ctx, func(tx *Tx) error { _, err := tx.InsertAutomation(ctx, bad, testTime); return err }); err == nil {
		t.Error("changed with item.created was stored")
	}
}

func TestLockBuiltinAgent(t *testing.T) {
	db := permissionsDB(t)
	ctx := context.Background()
	agent := "0193a5e0-0000-7000-8000-0000000e0a10"
	lock := func(kind string) (string, error) {
		var id string
		err := db.InTx(ctx, func(tx *Tx) error {
			var err error
			id, err = tx.LockBuiltinAgent(ctx, permAdmin, kind)
			return err
		})
		return id, err
	}
	if _, err := lock("automations"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("before = %v", err)
	}
	kind := "automations"
	err := db.InTx(ctx, func(tx *Tx) error {
		return tx.InsertAgentRecord(ctx, AgentRecord{Agent: Agent{ActorID: agent, OwnerActorID: permAdmin, AutonomyLevel: "auto",
			GrantedScopes: []string{"items:read"}, Builtin: &kind}, DisplayName: "Automations", Status: "active"}, testTime)
	})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := lock("automations"); err != nil || id != agent {
		t.Fatalf("after = %s, %v", id, err)
	}
	if _, err := lock("setup_assistant"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another kind = %v", err)
	}
	// Only the known kinds can be stored.
	other := "janitor"
	err = db.InTx(ctx, func(tx *Tx) error {
		return tx.InsertAgentRecord(ctx, AgentRecord{Agent: Agent{ActorID: "0193a5e0-0000-7000-8000-0000000e0a11", OwnerActorID: permAdmin,
			AutonomyLevel: "auto", Builtin: &other}, DisplayName: "x", Status: "active"}, testTime)
	})
	if err == nil {
		t.Fatal("an unknown kind was stored")
	}
}

func TestAutomationRuns_QueuedWithTheEvent(t *testing.T) {
	db := automationsDB(t)
	ctx := context.Background()
	const extra = "0193a5e0-0000-7000-8000-0000000e0a04" // created after autoPublic
	err := db.InTx(ctx, func(tx *Tx) error {
		_, err := tx.InsertAutomation(ctx, Automation{ID: extra, Name: "Everywhere too", Enabled: true, RunAsActorID: permAdmin,
			Trigger: AutomationTrigger{Event: "item.updated"}, Actions: json.RawMessage(`[]`)}, testTime)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	item := Subject{Kind: "item", ID: "0193a5e0-0000-7000-8000-0000000e0b01", ProjectID: permPublic}
	private := Subject{Kind: "item", ID: "0193a5e0-0000-7000-8000-0000000e0b02", ProjectID: permPrivate}
	comment := Subject{Kind: "comment", ID: "0193a5e0-0000-7000-8000-0000000e0b03", ProjectID: permPublic}
	for i, tc := range []struct {
		name  string
		event func(*NewEvent)
		want  []string
	}{
		{"an item change in the project", func(e *NewEvent) {}, []string{autoPublic, extra}},
		{"an item change in another project", func(e *NewEvent) { e.Subject = private }, []string{extra}},
		{"a comment", func(e *NewEvent) { e.Type, e.Subject = "comment.created", comment }, []string{autoWorkspace}},
		{"a disabled automation's event", func(e *NewEvent) { e.Type, e.Subject = "item.created", private }, nil},
		{"another event type", func(e *NewEvent) { e.Type = "item.deleted" }, nil},
		{"a configuration mutation's event", func(e *NewEvent) { e.MayTrigger = false }, nil},
		{"an automation's event", func(e *NewEvent) { e.AutomationID = autoPublic }, nil},
		{"an import's event", func(e *NewEvent) { e.ImportID = "0193a5e0-0000-7000-8000-0000000e0b04" }, nil},
	} {
		e := NewEvent{ID: fmt.Sprintf("0193a5e0-0000-7000-8000-%012x", 0xe0c0+i), Type: "item.updated", SchemaVersion: 1,
			ActorID: permAdmin, OnBehalfOfID: permAdmin, Subject: item, Payload: json.RawMessage(`{}`), OccurredAt: testTime, MayTrigger: true}
		tc.event(&e)
		var seq int64
		if err := db.InTx(ctx, func(tx *Tx) error { var err error; seq, err = tx.AppendEvent(ctx, e); return err }); err != nil {
			t.Fatal(err)
		}
		if got := outboxTargets(t, db, seq); !slices.Equal(got, prefixed(tc.want)) {
			t.Errorf("%s queued %v, want %v", tc.name, got, prefixed(tc.want))
		}
	}

	runs, err := db.ClaimAutomationRuns(ctx, testTime, time.Minute, 100)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range runs {
		if r.Attempts != 1 || r.Target != AutomationTargetPrefix+r.AutomationID {
			t.Errorf("run = %+v", r)
		}
		got = append(got, r.AutomationID)
	}
	if want := []string{autoPublic, extra, extra, autoWorkspace}; !slices.Equal(got, want) {
		t.Fatalf("claimed %v, want %v (event order, then creation order)", got, want)
	}
	if again, err := db.ClaimAutomationRuns(ctx, testTime, time.Minute, 100); err != nil || len(again) != 0 {
		t.Fatalf("claimed leased runs again: %+v, %v", again, err)
	}
	if err := db.InTx(ctx, func(tx *Tx) error {
		return tx.FinishOutboxRow(ctx, runs[0].EventSeq, runs[0].Target, true, testTime, testTime)
	}); err != nil {
		t.Fatal(err)
	}

	// Editing an automation drops its pending runs; finished ones stay.
	admin := session(permAdmin, "admin")
	err = db.InTx(ctx, func(tx *Tx) error {
		a, err := tx.LockAutomation(ctx, admin, extra)
		if err != nil {
			return err
		}
		if _, err := tx.UpdateAutomation(ctx, a, testTime); err != nil {
			return err
		}
		return tx.DeleteAutomation(ctx, autoWorkspace)
	})
	if err != nil {
		t.Fatal(err)
	}
	var pending, finished int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE delivered_at IS NULL), count(*) FILTER (WHERE delivered_at IS NOT NULL)
		FROM outbox WHERE target LIKE 'automation:%'`).Scan(&pending, &finished); err != nil {
		t.Fatal(err)
	}
	if pending != 0 || finished != 1 {
		t.Fatalf("after the edits: %d pending, %d finished; want 0 and 1", pending, finished)
	}
}

func prefixed(ids []string) []string {
	var out []string
	for _, id := range ids {
		out = append(out, AutomationTargetPrefix+id)
	}
	return out
}

func TestItemMatchesFilter(t *testing.T) {
	db := permissionsDB(t)
	ctx := context.Background()
	// An admin's agent without confidential:read, as automations act.
	agent := Viewer{ActorID: permAgent, PrincipalID: permAdmin, Role: "admin", Scopes: []string{"items:read"}, Now: testTime}
	all := filter.Node{Kind: filter.All}
	notMine, err := filter.Parse(json.RawMessage(`{"field":"assignee","op":"not_in","value":["@me"]}`), filter.Moment{Me: permMember})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		item    string
		project *string
		f       filter.Node
		want    bool
	}{
		{"a plain item", "pub1", nil, all, true},
		{"in the automation's project", "pub1", ptr(permPublic), all, true},
		{"outside the automation's project", "ws1", ptr(permPublic), all, false},
		{"a confidential item", "pub2", nil, all, false},
		{"an embargoed item", "ws4", nil, all, false},
		{"an embargo that is over", "ws5", nil, all, true},
		{"a filter that matches", "ws1", nil, notMine, true},
		{"a filter that doesn't", "ws3", nil, notMine, false},
		{"a missing item", "", nil, all, false},
	} {
		id := permItems[tc.item]
		if id == "" {
			id = "0193a5e0-0000-7000-8000-0000000e02ff"
		}
		if got, err := db.ItemMatchesFilter(ctx, agent, id, tc.project, tc.f); err != nil || got != tc.want {
			t.Errorf("%s: %v, %v; want %v", tc.name, got, err, tc.want)
		}
	}
	if _, err := db.pool.Exec(ctx, `UPDATE projects SET archived_at = $1 WHERE id = $2`, testTime, permPublic); err != nil {
		t.Fatal(err)
	}
	if got, err := db.ItemMatchesFilter(ctx, agent, permItems["pub1"], nil, all); err != nil || got {
		t.Errorf("an item in an archived project: %v, %v", got, err)
	}
}
