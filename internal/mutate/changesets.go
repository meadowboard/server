package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// changeSetStep is one configuration mutation of a change set.
type changeSetStep struct {
	Name    string          `json:"name"`
	Version int             `json:"version"`
	Args    json.RawMessage `json:"args"`
}

type createChangeSetArgs struct {
	ChangeSetID string          `json:"change_set_id"`
	Title       string          `json:"title"`
	RationaleMD *string         `json:"rationale_md"`
	Steps       []changeSetStep `json:"steps"`
	Source      json.RawMessage `json:"source"`
}

// createChangeSet stores a draft of configuration changes for an owner or
// admin to review (specs/mutations/createChangeSet.md). It never applies
// them.
func createChangeSet(ctx context.Context, m *Mutation) error {
	var a createChangeSetArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	title := domain.NormalizeText(a.Title)
	if !domain.TextLengthBetween(title, 1, 200) {
		return InvalidArg("/title")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "change_sets", a.ChangeSetID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/change_set_id"}
	}
	aliases := map[string]string{}
	steps, rej := changeSetSteps(m, a.Steps, aliases)
	if rej != nil {
		return rej
	}
	rawSteps, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	rawAliases, err := json.Marshal(aliases)
	if err != nil {
		return err
	}
	c := store.ChangeSet{
		ID: a.ChangeSetID, Title: title, RationaleMD: normalizedMarkdown(a.RationaleMD),
		AuthorID: m.Caller.Actor.ID, OnBehalfOfID: m.Caller.Viewer.PrincipalID, Status: "open",
		Steps: rawSteps, Aliases: rawAliases, Evidence: m.evidence, Source: nullableJSON(a.Source), CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertChangeSet(ctx, c); err != nil {
		return err
	}
	return m.Emit(ctx, "change_set.created", store.Subject{Kind: "change_set", ID: c.ID}, struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}{wire.FromChangeSet(c)})
}

// changeSetSteps checks every step of a change set and replaces its
// {"$new": alias} placeholders with ids, adding them to aliases. Each step
// must be a configuration mutation in a supported version whose args,
// once resolved, match its args schema.
func changeSetSteps(m *Mutation, steps []changeSetStep, aliases map[string]string) ([]changeSetStep, *Rejection) {
	out := make([]changeSetStep, 0, len(steps))
	for i, st := range steps {
		at := "/steps/" + strconv.Itoa(i)
		s, ok := m.exec.Catalog.Lookup(st.Name)
		if !ok || s.Config == nil {
			return nil, &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.unknown", Detail: at + "/name"}
		}
		if !s.SupportsVersion(st.Version) {
			return nil, &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.version_unsupported", Detail: at + "/version"}
		}
		if _, ok := m.exec.Handlers[st.Name]; !ok {
			return nil, &Rejection{HTTPStatus: http.StatusNotImplemented, ReasonKey: "mutation.not_implemented", Detail: at + "/name"}
		}
		dec := json.NewDecoder(bytes.NewReader(st.Args))
		dec.UseNumber()
		var doc any
		if err := dec.Decode(&doc); err != nil {
			return nil, InvalidArg(at + "/args")
		}
		resolved, bad, ok := domain.ResolveAliases(doc, aliases, m.NewID)
		if !ok {
			return nil, InvalidArg(at + "/args" + bad)
		}
		args, err := json.Marshal(resolved)
		if err != nil {
			return nil, InvalidArg(at + "/args")
		}
		var argsErr *spec.ArgsError
		if err := s.ValidateArgs(args); errors.As(err, &argsErr) {
			return nil, InvalidArg(at + "/args" + argsErr.Field)
		} else if err != nil {
			return nil, InvalidArg(at + "/args")
		}
		out = append(out, changeSetStep{Name: st.Name, Version: st.Version, Args: args})
	}
	return out, nil
}

// lockOpenChangeSet locks an open change set the caller may change: its
// author, the person an agent drafted it for, or an owner or admin.
func lockOpenChangeSet(ctx context.Context, m *Mutation, id string) (store.ChangeSet, error) {
	if m.Caller.Viewer.Role == "guest" {
		return store.ChangeSet{}, Reject(http.StatusForbidden, "permission.denied")
	}
	c, err := m.Tx.LockChangeSet(ctx, m.Caller.Viewer, id)
	if errors.Is(err, store.ErrNotFound) {
		return c, m.Reject("change_set.not_found")
	} else if err != nil {
		return c, err
	}
	if c.Status != "open" {
		return c, m.Reject("change_set.not_open")
	}
	return c, nil
}

type updateChangeSetArgs struct {
	ChangeSetID string `json:"change_set_id"`
	Fields      struct {
		Title       *string         `json:"title"`
		RationaleMD json.RawMessage `json:"rationale_md"`
		Steps       []changeSetStep `json:"steps"`
		Source      json.RawMessage `json:"source"`
	} `json:"fields"`
}

// updateChangeSet replaces the title, rationale or steps of an open change
// set (specs/mutations/updateChangeSet.md). Aliases keep the ids they were
// given, so steps that name them still refer to the same entities.
func updateChangeSet(ctx context.Context, m *Mutation) error {
	var a updateChangeSetArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockOpenChangeSet(ctx, m, a.ChangeSetID)
	if err != nil {
		return err
	}
	next := c
	if a.Fields.Title != nil {
		next.Title = domain.NormalizeText(*a.Fields.Title)
		if !domain.TextLengthBetween(next.Title, 1, 200) {
			return InvalidArg("/fields/title")
		}
	}
	if len(a.Fields.RationaleMD) > 0 {
		var r *string
		if err := json.Unmarshal(a.Fields.RationaleMD, &r); err != nil {
			return InvalidArg("/fields/rationale_md")
		}
		next.RationaleMD = normalizedMarkdown(r)
	}
	if a.Fields.Steps != nil {
		aliases := map[string]string{}
		if err := json.Unmarshal(c.Aliases, &aliases); err != nil {
			return err
		}
		steps, rej := changeSetSteps(m, a.Fields.Steps, aliases)
		if rej != nil {
			rej.Detail = "/fields" + rej.Detail
			return rej
		}
		if next.Steps, err = json.Marshal(steps); err != nil {
			return err
		}
		if next.Aliases, err = json.Marshal(aliases); err != nil {
			return err
		}
	}
	if len(a.Fields.Source) > 0 {
		next.Source = nullableJSON(a.Fields.Source)
	}
	if next.Title == c.Title && sameText(next.RationaleMD, c.RationaleMD) && sameJSON(next.Steps, c.Steps) && sameJSON(next.Aliases, c.Aliases) &&
		sameOptionalJSON(next.Source, c.Source) {
		return nil // nothing changes
	}
	if next.Version, err = m.Tx.UpdateChangeSet(ctx, next, m.Now); err != nil {
		return err
	}
	next.UpdatedAt = m.Now
	return m.Emit(ctx, "change_set.updated", store.Subject{Kind: "change_set", ID: c.ID}, struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}{wire.FromChangeSet(next)})
}

type discardChangeSetArgs struct {
	ChangeSetID string `json:"change_set_id"`
}

// discardChangeSet drops an open change set without applying it.
func discardChangeSet(ctx context.Context, m *Mutation) error {
	var a discardChangeSetArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	c, err := lockOpenChangeSet(ctx, m, a.ChangeSetID)
	if err != nil {
		return err
	}
	c.Status = "discarded"
	if _, err := m.Tx.UpdateChangeSet(ctx, c, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "change_set.discarded", store.Subject{Kind: "change_set", ID: c.ID}, struct {
		Title string `json:"title"`
	}{c.Title})
}

// nullableJSON returns nil for an absent or null JSON value, otherwise the
// value.
func nullableJSON(v json.RawMessage) json.RawMessage {
	if len(v) == 0 || string(bytes.TrimSpace(v)) == "null" {
		return nil
	}
	return v
}

// sameOptionalJSON is sameJSON where either side may be absent.
func sameOptionalJSON(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	return sameJSON(a, b)
}

func sameText(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// sameJSON reports whether two JSON documents hold the same value,
// whatever their formatting.
func sameJSON(a, b json.RawMessage) bool {
	decode := func(raw json.RawMessage) (any, bool) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var v any
		return v, dec.Decode(&v) == nil
	}
	va, okA := decode(a)
	vb, okB := decode(b)
	return okA && okB && reflect.DeepEqual(va, vb)
}

type applyChangeSetArgs struct {
	ChangeSetID           string `json:"change_set_id"`
	ExpectedConfigVersion int64  `json:"expected_config_version"`
}

// applyChangeSet applies every step of an open change set in one
// transaction (specs/mutations/applyChangeSet.md). Only human owners and
// admins apply; the steps run as the author, so the change set's events
// keep its provenance, and refer to this mutation.
func applyChangeSet(ctx context.Context, m *Mutation) error {
	var a applyChangeSetArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if role := m.Caller.Viewer.Role; role != "owner" && role != "admin" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	c, err := lockOpenChangeSet(ctx, m, a.ChangeSetID)
	if err != nil {
		return err
	}
	version, err := m.Tx.LockConfigVersion(ctx)
	if err != nil {
		return err
	}
	if version != a.ExpectedConfigVersion {
		return &Conflict{Current: map[string]any{"config_version": version}}
	}
	steps, rej, err := m.exec.runChangeSet(ctx, m.Tx, m.Caller, c, m)
	if err != nil {
		return err
	} else if rej != nil {
		return rej
	}
	// Undo runs the steps' inverses last step first.
	inverse := []changeSetStep{}
	for _, st := range slices.Backward(steps) {
		inverse = append(inverse, st.inverse...)
	}
	rawInverse, err := json.Marshal(inverse)
	if err != nil {
		return err
	}
	rawApplied, err := json.Marshal(appliedSteps(steps))
	if err != nil {
		return err
	}
	if version, err = m.Tx.BumpConfigVersion(ctx, m.Now); err != nil {
		return err
	}
	if _, err := m.Tx.MarkChangeSetApplied(ctx, c.ID, m.Caller.Actor.ID, version, rawInverse, rawApplied, m.Now); err != nil {
		return err
	}
	return m.Emit(ctx, "change_set.applied", store.Subject{Kind: "change_set", ID: c.ID}, struct {
		AppliedBy     string `json:"applied_by_actor_id"`
		ConfigVersion int64  `json:"config_version"`
		Title         string `json:"title"`
	}{m.Caller.Actor.ID, version, c.Title})
}

// appliedStep is a ChangeSetAppliedStep: what a step did when its change
// set was applied.
type appliedStep struct {
	Index         int             `json:"index"`
	Name          string          `json:"name"`
	Irreversible  bool            `json:"irreversible"`
	ItemsAffected int             `json:"items_affected"`
	Effects       []appliedEffect `json:"effects"`
}

type appliedEffect struct {
	Type    string          `json:"type"`
	Subject appliedSubject  `json:"subject"`
	Payload json.RawMessage `json:"payload"`
}

type appliedSubject struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	ProjectID string `json:"project_id,omitempty"`
}

// appliedSteps keeps what each step of an applied change set did, in the
// shape a preview reports it, so the change set can still be shown once
// it can no longer be previewed.
func appliedSteps(steps []StepPreview) []appliedStep {
	out := make([]appliedStep, 0, len(steps))
	for _, st := range steps {
		a := appliedStep{Index: st.Index, Name: st.Name, Irreversible: st.Irreversible, ItemsAffected: st.ItemsAffected, Effects: []appliedEffect{}}
		for _, e := range st.Effects {
			a.Effects = append(a.Effects, appliedEffect{Type: e.Type, Subject: appliedSubject{Kind: e.Subject.Kind, ID: e.Subject.ID, ProjectID: e.Subject.ProjectID}, Payload: e.Payload})
		}
		out = append(out, a)
	}
	return out
}

type revertChangeSetArgs struct {
	ChangeSetID       string `json:"change_set_id"`
	RevertChangeSetID string `json:"revert_change_set_id"`
	Title             string `json:"title"`
}

// revertChangeSet drafts a new change set that undoes an applied one,
// from the inverse steps recorded when it was applied
// (specs/mutations/revertChangeSet.md). Like any change set, it is
// previewed and applied before anything changes.
func revertChangeSet(ctx context.Context, m *Mutation) error {
	var a revertChangeSetArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if role := m.Caller.Viewer.Role; role != "owner" && role != "admin" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	title := domain.NormalizeText(a.Title)
	if !domain.TextLengthBetween(title, 1, 200) {
		return InvalidArg("/title")
	}
	orig, err := m.Tx.LockChangeSet(ctx, m.Caller.Viewer, a.ChangeSetID)
	if errors.Is(err, store.ErrNotFound) {
		return m.Reject("change_set.not_found")
	} else if err != nil {
		return err
	}
	if orig.Status != "applied" {
		return m.Reject("change_set.not_applied")
	}
	var inverse []changeSetStep
	if len(orig.InverseSteps) > 0 {
		if err := json.Unmarshal(orig.InverseSteps, &inverse); err != nil {
			return err
		}
	}
	if len(inverse) == 0 {
		return m.Reject("change_set.nothing_to_revert")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "change_sets", a.RevertChangeSetID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/revert_change_set_id"}
	}
	c := store.ChangeSet{
		ID: a.RevertChangeSetID, Title: title, AuthorID: m.Caller.Actor.ID, OnBehalfOfID: m.Caller.Viewer.PrincipalID, Status: "open",
		Steps: orig.InverseSteps, Aliases: json.RawMessage(`{}`), RevertsID: orig.ID, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1,
	}
	if err := m.Tx.InsertChangeSet(ctx, c); err != nil {
		return err
	}
	return m.Emit(ctx, "change_set.created", store.Subject{Kind: "change_set", ID: c.ID}, struct {
		ChangeSet wire.ChangeSet `json:"change_set"`
	}{wire.FromChangeSet(c)})
}
