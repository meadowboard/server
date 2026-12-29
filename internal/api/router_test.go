package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type echoMessages struct{}

func (echoMessages) Message(_, key string) string { return "msg:" + key }

// fakeDirectory maps slugs to workspaces. A key "role:<account id>" holds
// that account's role in every workspace in Status.
type fakeDirectory map[string]store.WorkspaceBySlug

func (f fakeDirectory) GetMemberRole(_ context.Context, _, accountID string) (string, error) {
	m, ok := f["role:"+accountID]
	if !ok {
		return "", store.ErrNotFound
	}
	return m.Status, nil
}

// ListWorkspaceMembers lists the "role:" entries by account id, all
// joined at the same time, with the email <account id>@example.org.
func (f fakeDirectory) ListWorkspaceMembers(_ context.Context, _, role string, after *store.MemberCursor, limit int) ([]store.WorkspaceMember, error) {
	var out []store.WorkspaceMember
	for key, w := range f {
		id, ok := strings.CutPrefix(key, "role:")
		if !ok || (role != "" && w.Status != role) || (after != nil && id <= after.AccountID) {
			continue
		}
		out = append(out, store.WorkspaceMember{AccountID: id, Email: id + "@example.org", Role: w.Status, JoinedAt: fakeJoinedAt})
	}
	slices.SortFunc(out, func(a, b store.WorkspaceMember) int { return strings.Compare(a.AccountID, b.AccountID) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

var fakeJoinedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func (f fakeDirectory) CountWorkspaceOwners(ctx context.Context, ws string) (int, error) {
	owners, err := f.ListWorkspaceMembers(ctx, ws, "owner", nil, 1000)
	return len(owners), err
}

// IsMemberEmail matches <account id>@example.org of the "role:" entries.
func (f fakeDirectory) IsMemberEmail(_ context.Context, _, email string) (bool, error) {
	id, ok := strings.CutSuffix(strings.ToLower(email), "@example.org")
	_, member := f["role:"+id]
	return ok && member, nil
}

// ApplyMemberChange changes the "role:" entry, ignoring seq. It fails
// while the key "down" exists.
func (f fakeDirectory) ApplyMemberChange(_ context.Context, _, accountID, role string, _ int64, _ time.Time) error {
	if _, down := f["down"]; down {
		return errors.New("control plane down")
	}
	if _, ok := f["role:"+accountID]; !ok {
		return nil
	}
	if role == "" {
		delete(f, "role:"+accountID)
	} else {
		f["role:"+accountID] = store.WorkspaceBySlug{Status: role}
	}
	return nil
}

// EraseAccount remembers the account under "erased:".
func (f fakeDirectory) EraseAccount(_ context.Context, _, accountID string) error {
	if _, down := f["down"]; down {
		return errors.New("control plane down")
	}
	f["erased:"+accountID] = store.WorkspaceBySlug{}
	return nil
}

// GetAccount returns an account with the email <account id>@example.org.
func (f fakeDirectory) GetAccount(_ context.Context, id string) (store.Account, error) {
	return store.Account{ID: id, Email: id + "@example.org"}, nil
}

// AddMember sets the "role:" entry, ignoring seq. It fails while the key
// "down" exists.
func (f fakeDirectory) AddMember(_ context.Context, _, accountID, role string, _ int64, _ time.Time) error {
	if _, down := f["down"]; down {
		return errors.New("control plane down")
	}
	f["role:"+accountID] = store.WorkspaceBySlug{Status: role}
	return nil
}

func (f fakeDirectory) GetWorkspaceBySlug(_ context.Context, slug string) (store.WorkspaceBySlug, error) {
	if slug == "broken" {
		return store.WorkspaceBySlug{}, errors.New("control plane down")
	}
	w, ok := f[slug]
	if !ok {
		return store.WorkspaceBySlug{}, store.ErrNotFound
	}
	return w, nil
}

type fakePools struct{ err error }

func (f fakePools) Get(context.Context, string, string) (*store.DB, error) { return nil, f.err }

func newTestAPI(pools WorkspacePools) *API {
	a := New(Options{
		Messages: echoMessages{},
		Routing:  WorkspaceRouting{BaseDomain: "meadowboard.test", DefaultSlug: "home"},
		Directory: fakeDirectory{
			"acme":   {WorkspaceRoute: store.WorkspaceRoute{ID: "id-acme", Slug: "acme"}, Status: "active"},
			"home":   {WorkspaceRoute: store.WorkspaceRoute{ID: "id-home", Slug: "home"}, Status: "active"},
			"frozen": {WorkspaceRoute: store.WorkspaceRoute{ID: "id-frozen", Slug: "frozen"}, Status: "suspended"},
		},
		Pools: pools,
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	a.Handle("GET /v1/probe", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, _ := WorkspaceFrom(r.Context())
		_, _ = io.WriteString(w, ws.ID)
	}))
	a.Handle("GET /v1/panic", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	return a
}

func TestAPI_ResolvesWorkspaceFromHost(t *testing.T) {
	tests := []struct {
		host       string
		wantStatus int
		wantBody   string
		wantReason string
	}{
		{host: "acme.meadowboard.test", wantStatus: 200, wantBody: "id-acme"},
		{host: "ACME.meadowboard.test:8443", wantStatus: 200, wantBody: "id-acme"},
		{host: "localhost:8080", wantStatus: 200, wantBody: "id-home"},
		{host: "a.b.meadowboard.test", wantStatus: 200, wantBody: "id-home"},
		{host: "nope.meadowboard.test", wantStatus: 404, wantReason: "problem.workspace_unknown"},
		{host: "frozen.meadowboard.test", wantStatus: 503, wantReason: "problem.workspace_unavailable"},
		{host: "broken.meadowboard.test", wantStatus: 500, wantReason: "problem.internal"},
	}
	a := newTestAPI(fakePools{})
	for _, tt := range tests {
		t.Run(tt.host, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/probe", nil)
			req.Host = tt.host
			rec := httptest.NewRecorder()
			a.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tt.wantStatus, rec.Body)
			}
			if tt.wantReason != "" {
				assertProblem(t, rec, tt.wantStatus, tt.wantReason)
				return
			}
			if rec.Body.String() != tt.wantBody {
				t.Fatalf("body = %q, want %q", rec.Body, tt.wantBody)
			}
		})
	}
}

func TestAPI_WorkspaceDatabaseUnavailable(t *testing.T) {
	a := newTestAPI(fakePools{err: errors.New("dial tcp: refused")})
	req := httptest.NewRequest(http.MethodGet, "/v1/probe", nil)
	req.Host = "acme.meadowboard.test"
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, req)
	assertProblem(t, rec, 503, "problem.workspace_unavailable")
}

func TestAPI_UnknownEndpointIsAProblem(t *testing.T) {
	a := newTestAPI(fakePools{})
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/does-not-exist", nil))
	assertProblem(t, rec, 404, "problem.not_found")
}

func TestAPI_PanicBecomesInternalProblem(t *testing.T) {
	a := newTestAPI(fakePools{})
	rec := httptest.NewRecorder()
	a.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/panic", nil))
	assertProblem(t, rec, 500, "problem.internal")
}

func assertProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, reason string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d", rec.Code, status)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("Content-Type = %q, want application/problem+json", ct)
	}
	var p Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	want := Problem{Type: problemTypeBase + reason, Title: "msg:" + reason, Status: status, ReasonKey: reason}
	p.Detail = "" // callers that care check it themselves
	if p != want {
		t.Fatalf("problem = %+v, want %+v", p, want)
	}
}
