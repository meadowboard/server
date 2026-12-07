package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

const maxMutationBytes = maxBodyBytes

type mutationResultJSON struct {
	Status     string          `json:"status"`
	Seq        int64           `json:"seq,omitempty"`
	ProposalID string          `json:"proposal_id,omitempty"`
	Current    json.RawMessage `json:"current,omitempty"`
}

// submitMutation is POST /v1/mutations. Applied, proposed and conflicting
// mutations answer 200 with a MutationResult; rejections answer with a
// problem whose reason_key says why (specs/mutations/README.md).
func (a *API) submitMutation(w http.ResponseWriter, r *http.Request) {
	var req mutate.Request
	if !a.decodeJSONBody(w, r, &req, false) {
		return
	}
	if !isUUID(req.ClientMutationID) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "mutation.args_invalid", "/client_mutation_id")
		return
	}
	if len(req.Args) == 0 {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "mutation.args_invalid", "/args")
		return
	}
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load mutation catalogue", err)
		return
	}
	p, _ := PrincipalFrom(r.Context())
	ws, _ := WorkspaceFrom(r.Context())
	p, rej, err := a.viaApp(r.Context(), ws, p, req.ViaApp)
	if err != nil {
		a.internalError(w, r, "resolve via_app", err)
		return
	}
	if rej != nil {
		writeProblem(w, r, a.opts.Messages, rej.HTTPStatus, rej.ReasonKey)
		return
	}
	ex := a.executor(ws, catalog)
	res, err := ex.Submit(r.Context(), mutate.Caller{Actor: p.Actor, Viewer: p.Viewer(a.opts.Clock.Now())}, req)
	if err != nil && r.Context().Err() != nil {
		return // the client went away
	}
	if err != nil {
		a.internalError(w, r, "submit mutation", err)
		return
	}
	_, known := catalog.Lookup(req.Name)
	a.opts.Metrics.mutation(req.Name, res.Status, known)
	if res.Seq > 0 {
		a.streams.notify(ws.ID) // open sync streams send the new events now
	}
	if res.Status == "rejected" {
		writeProblemDetail(w, r, a.opts.Messages, res.HTTPStatus, res.ReasonKey, res.Detail)
		return
	}
	writeJSON(w, http.StatusOK, mutationResultJSON{Status: res.Status, Seq: res.Seq, ProposalID: res.ProposalID, Current: res.Current})
}

// mutationPolicyJSON is the MutationPolicy schema.
type mutationPolicyJSON struct {
	Name       string       `json:"name"`
	Versions   []int        `json:"versions"`
	Scopes     []string     `json:"scopes"`
	Actors     []string     `json:"actors"`
	Risk       string       `json:"risk"`
	Proposable bool         `json:"proposable"`
	Config     *spec.Config `json:"config"`
}

// listMutations is GET /v1/mutations: every mutation's policy, so clients
// can tell, for example, which changes an app requests are high risk
// (specs/mutations/README.md).
func (a *API) listMutations(w http.ResponseWriter, r *http.Request) {
	catalog, err := spec.Mutations()
	if err != nil {
		a.internalError(w, r, "load mutation catalogue", err)
		return
	}
	out := struct {
		Mutations []mutationPolicyJSON `json:"mutations"`
	}{Mutations: []mutationPolicyJSON{}}
	for _, name := range catalog.Names() {
		m, _ := catalog.Lookup(name)
		out.Mutations = append(out.Mutations, mutationPolicyJSON{Name: m.Name, Versions: nonNil(m.Versions), Scopes: nonNil(m.Scopes),
			Actors: nonNil(m.Actors), Risk: m.Risk, Proposable: m.Proposable, Config: m.Config})
	}
	writeJSON(w, http.StatusOK, out)
}

// nonNil returns s, or an empty slice for nil, so JSON has [] not null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// viaApp returns the principal a mutation runs as when it names the app
// that requested it through the app bridge (MutationEnvelope.via_app,
// specs/app-bridge.md): the app, acting for the signed-in person with the
// person's role and the app's granted scopes, so both must allow the
// change. Only a person's session may name an app, and only an installed,
// active one; anything else is permission.denied (specs/mutations/README.md).
// Without via_app it returns p unchanged.
func (a *API) viaApp(ctx context.Context, ws Workspace, p Principal, appID string) (Principal, *mutate.Rejection, error) {
	if appID == "" {
		return p, nil, nil
	}
	denied := mutate.Reject(http.StatusForbidden, "permission.denied")
	if p.SessionID == "" || p.Actor.Kind != "human" || !isUUID(appID) {
		return p, denied, nil
	}
	app, err := ws.DB.GetInstalledApp(ctx, appID)
	if errors.Is(err, store.ErrNotFound) {
		return p, denied, nil
	} else if err != nil {
		return p, nil, err
	}
	actor, err := ws.DB.GetActor(ctx, app.ActorID)
	if errors.Is(err, store.ErrNotFound) {
		return p, denied, nil
	} else if err != nil {
		return p, nil, err
	}
	if actor.Kind != "app" || actor.Status != "active" {
		return p, denied, nil
	}
	return Principal{Actor: actor, OnBehalfOfID: p.Actor.ID, Role: p.Role, Scopes: append([]string{}, app.GrantedScopes...)}, nil, nil
}

// executor returns the mutation executor for a workspace.
// Executor returns the mutation executor of a workspace, the one that
// POST /v1/mutations and the sync socket use, for server-side callers
// such as the automation runner.
func (a *API) Executor(workspaceID string, db *store.DB) (mutate.Executor, error) {
	catalog, err := spec.Mutations()
	if err != nil {
		return mutate.Executor{}, err
	}
	return a.executor(Workspace{ID: workspaceID, DB: db}, catalog), nil
}

func (a *API) executor(ws Workspace, catalog *spec.Catalog) mutate.Executor {
	return mutate.Executor{DB: ws.DB, Clock: a.opts.Clock, IDs: a.opts.IDs, Catalog: catalog, Handlers: mutate.Handlers(),
		RoleOf: func(ctx context.Context, actor store.Actor) (string, error) {
			role, err := a.roleOf(ctx, ws, actor)
			if errors.Is(err, errUnauthenticated) {
				return "", store.ErrNotFound
			}
			return role, err
		},
		WorkspaceID: ws.ID,
		Admins: func(ctx context.Context) ([]string, error) {
			return a.workspaceAdmins(ctx, ws)
		},
		Push:             a.opts.VAPID != nil,
		Members:          a.opts.Directory,
		InvitationEmails: a.opts.InvitationEmails,
		Message:          a.opts.Messages.Message,
	}
}

// workspaceAdmins returns the actor ids of the workspace's active human
// owners and admins.
func (a *API) workspaceAdmins(ctx context.Context, ws Workspace) ([]string, error) {
	var accounts []string
	for _, role := range []string{"owner", "admin"} {
		var after *store.MemberCursor
		for {
			page, err := a.opts.Directory.ListWorkspaceMembers(ctx, ws.ID, role, after, 500)
			if err != nil {
				return nil, err
			}
			for _, m := range page {
				accounts = append(accounts, m.AccountID)
			}
			if len(page) < 500 {
				break
			}
			last := page[len(page)-1]
			after = &store.MemberCursor{JoinedAt: last.JoinedAt, AccountID: last.AccountID}
		}
	}
	actors, err := ws.DB.HumanActorsByAccount(ctx, accounts)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, account := range accounts {
		if actor, ok := actors[account]; ok && actor.Status == "active" {
			ids = append(ids, actor.ID)
		}
	}
	return ids, nil
}
