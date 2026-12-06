package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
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
