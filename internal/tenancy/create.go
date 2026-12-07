package tenancy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// slugPattern is a workspace slug: one DNS label of lowercase letters,
// digits and inner hyphens, because a slug can be a host name under
// MB_BASE_DOMAIN (specs/operations.md, Creating a workspace).
var slugPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// ErrWorkspaceExists is returned by Creator.Create when the slug is taken
// and IfMissing is not set.
var ErrWorkspaceExists = errors.New("tenancy: a workspace with this slug exists")

// NewWorkspace is a workspace to create, with its first owner.
type NewWorkspace struct {
	Slug       string
	Name       string // the operator's label; defaults to the slug
	DSNRef     string // where the database's connection string comes from, such as env:MB_WS_ACME
	OwnerEmail string
	Locale     string // the owner account's locale, if the account is new
	// IfMissing makes Create succeed when the workspace exists with the
	// same DSNRef: it then only makes sure the owner is a member.
	IfMissing bool
}

// Created is the outcome of Creator.Create.
type Created struct {
	ID           string
	Existed      bool // the workspace was there already
	OwnerExisted bool // the owner was a member already
}

// Creator adds a workspace to the control plane, migrates its database and
// makes a person its first owner.
type Creator struct {
	ControlPlane *store.DB
	ResolveDSN   func(ctx context.Context, ref string) (string, error)
	Open         func(ctx context.Context, dsn string) (*store.DB, error)
	// Migrate brings the control plane and every workspace up to the
	// current schema. It fails if any of them failed.
	Migrate func(ctx context.Context) error
	// ApplyMemberChanges applies a workspace's pending membership changes
	// to the control plane (events.ApplyMemberChanges).
	ApplyMemberChanges func(ctx context.Context, db *store.DB, workspaceID string, now time.Time) error
	NewID              func() uuid.UUID
	Now                func() time.Time
}

// Validate checks a NewWorkspace without touching any database.
func (w NewWorkspace) Validate() error {
	if !slugPattern.MatchString(w.Slug) {
		return fmt.Errorf("slug %q: use 1 to 63 lowercase letters, digits and hyphens, not starting or ending with a hyphen", w.Slug)
	}
	if n := utf8.RuneCountInString(w.Name); n > 100 || strings.TrimSpace(w.Name) != w.Name {
		return fmt.Errorf("name %q: use at most 100 characters without leading or trailing spaces", w.Name)
	}
	if !strings.HasPrefix(w.DSNRef, "env:") || len(w.DSNRef) == len("env:") {
		return fmt.Errorf("database %q: use env:<VARIABLE>", w.DSNRef)
	}
	addr, err := mail.ParseAddress(w.OwnerEmail)
	if err != nil || addr.Address != w.OwnerEmail || addr.Name != "" {
		return fmt.Errorf("owner %q is not an email address", w.OwnerEmail)
	}
	return nil
}

// Create creates the workspace, or with IfMissing finds it, then makes
// the owner a member with the owner role unless they are a member
// already. Running it again after a failure finishes the job.
func (c *Creator) Create(ctx context.Context, w NewWorkspace) (Created, error) {
	if err := w.Validate(); err != nil {
		return Created{}, err
	}
	if w.Name == "" {
		w.Name = w.Slug
	}
	if w.Locale == "" {
		w.Locale = "en"
	}
	dsn, err := c.ResolveDSN(ctx, w.DSNRef)
	if err != nil {
		return Created{}, err
	}
	// The control plane must be on the current schema before a workspace
	// can be added to it.
	if err := c.Migrate(ctx); err != nil {
		return Created{}, err
	}
	var out Created
	id := c.NewID().String()
	err = c.ControlPlane.CreateWorkspace(ctx, store.NewWorkspace{ID: id, Slug: w.Slug, Name: w.Name, Region: "default",
		DSNRef: w.DSNRef, CreatedAt: c.Now()})
	switch {
	case errors.Is(err, store.ErrWorkspaceExists):
		if !w.IfMissing {
			return Created{}, ErrWorkspaceExists
		}
		existing, err := c.ControlPlane.GetWorkspaceBySlug(ctx, w.Slug)
		if err != nil {
			return Created{}, err
		}
		if existing.DSNRef != w.DSNRef {
			return Created{}, fmt.Errorf("workspace %q exists with database %s, not %s", w.Slug, existing.DSNRef, w.DSNRef)
		}
		if existing.Status != "active" {
			return Created{}, fmt.Errorf("workspace %q exists and is %s", w.Slug, existing.Status)
		}
		id, out.Existed = existing.ID, true
	case err != nil:
		return Created{}, err
	}
	out.ID = id
	// Now the new workspace's database is migrated as well.
	if err := c.Migrate(ctx); err != nil {
		return out, err
	}
	db, err := c.Open(ctx, dsn)
	if err != nil {
		return out, err
	}
	defer db.Close()
	existed, err := c.addOwner(ctx, db, id, w)
	out.OwnerExisted = existed
	return out, err
}

// addOwner makes the person a member with the owner role, unless they are
// a member already. The events have the new owner as their actor: nobody
// else is in the workspace yet to act for them.
func (c *Creator) addOwner(ctx context.Context, db *store.DB, workspaceID string, w NewWorkspace) (bool, error) {
	now := c.Now()
	name, _, _ := strings.Cut(w.OwnerEmail, "@")
	acc, err := c.ControlPlane.EnsureAccount(ctx, store.NewAccount{ID: c.NewID().String(), Email: w.OwnerEmail,
		DisplayName: name, Locale: w.Locale, TimeZone: "UTC", CreatedAt: now})
	if err != nil {
		return false, err
	}
	existed := false
	err = db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.LockMemberChanges(ctx); err != nil {
			return err
		}
		_, err := tx.HumanActorByAccount(ctx, acc.ID)
		switch {
		case err == nil:
			// A member already, or a removed one: either way someone
			// decided, so it is left as it is.
			existed = true
			return nil
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		display := acc.DisplayName
		if display == "" {
			display = name
		}
		actor := store.Actor{ID: c.NewID().String(), Kind: "human", AccountID: acc.ID, DisplayName: display, Status: "active"}
		if err := tx.InsertActor(ctx, actor, now); err != nil {
			return err
		}
		subject := store.Subject{Kind: "actor", ID: actor.ID}
		appendEvent := func(eventType string, payload any, outbox ...string) error {
			raw, err := json.Marshal(payload)
			if err != nil {
				return err
			}
			_, err = tx.AppendEvent(ctx, store.NewEvent{ID: c.NewID().String(), Type: eventType, SchemaVersion: 1,
				ActorID: actor.ID, OnBehalfOfID: actor.ID, Subject: subject, Payload: raw, OccurredAt: now, Outbox: outbox})
			return err
		}
		if err := appendEvent("actor.created", struct {
			Actor wire.Actor `json:"actor"`
		}{wire.Actor{ID: actor.ID, Kind: "human", DisplayName: actor.DisplayName}}); err != nil {
			return err
		}
		return appendEvent("member.added", struct {
			Role string `json:"role"`
		}{"owner"}, store.ControlPlaneTarget)
	})
	if err != nil {
		return false, err
	}
	// The server also applies membership changes from the outbox, so a
	// failure here is repaired once it runs.
	return existed, c.ApplyMemberChanges(ctx, db, workspaceID, c.Now())
}
