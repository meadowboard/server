package mutate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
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
		Steps: rawSteps, Aliases: rawAliases, Evidence: m.evidence, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1,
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
