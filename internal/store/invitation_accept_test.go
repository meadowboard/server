package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestInvitationAcceptance(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	const inv, kaiAccount, kai = "0193a5e0-0000-7000-8000-00000000f901", "0193a5e0-0000-7000-8000-00000000b002", "0193a5e0-0000-7000-8000-00000000a003"
	err := db.InTx(ctx, func(tx *Tx) error {
		return tx.InsertInvitation(ctx, Invitation{ID: inv, Email: "Kai@Example.com", Role: "guest", InvitedByID: humanID,
			CreatedAt: testTime, ExpiresAt: testTime.Add(InvitationValidity)})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := db.PendingInvitationByEmail(ctx, "kai@example.COM", testTime); err != nil || got.ID != inv || got.Role != "guest" {
		t.Fatalf("pending = %+v, %v", got, err)
	}
	if _, err := db.PendingInvitationByEmail(ctx, "kai@example.com", testTime.Add(InvitationValidity)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired: %v", err)
	}

	err = db.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.HumanActorByAccount(ctx, kaiAccount); !errors.Is(err, ErrNotFound) {
			t.Errorf("actor before = %v", err)
		}
		if err := tx.InsertActor(ctx, Actor{ID: kai, Kind: "human", AccountID: kaiAccount, DisplayName: "Kai", Status: "active"}, testTime); err != nil {
			return err
		}
		a, err := tx.HumanActorByAccount(ctx, kaiAccount)
		if err != nil || a.ID != kai || a.Status != "active" {
			t.Errorf("actor = %+v, %v", a, err)
		}
		if err := tx.MarkInvitationAccepted(ctx, inv, kai, testTime.Add(time.Minute)); err != nil {
			return err
		}
		_, err = tx.AppendEvent(ctx, NewEvent{ID: "0193a5e0-0000-7000-8000-00000000e901", Type: "member.added", SchemaVersion: 1,
			ActorID: kai, OnBehalfOfID: humanID, Subject: Subject{Kind: "actor", ID: kai}, Payload: []byte(`{"role":"guest"}`),
			OccurredAt: testTime, Outbox: []string{ControlPlaneTarget}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.PendingInvitationByEmail(ctx, "kai@example.com", testTime); !errors.Is(err, ErrNotFound) {
		t.Fatalf("accepted is still pending: %v", err)
	}
	changes, err := db.PendingMemberChanges(ctx, 10)
	if err != nil || len(changes) != 1 || changes[0].Type != "member.added" || changes[0].AccountID != kaiAccount || changes[0].ActorStatus != "active" {
		t.Fatalf("changes = %+v, %v", changes, err)
	}
}
