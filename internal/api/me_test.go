package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/auth"
	"github.com/meadowboard/server/internal/domain/domaintest"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

func TestMain(m *testing.M) { storetest.Main(m) }

const (
	testHumanID = "0193a5e0-0000-7000-8000-00000000a001"
	testAgentID = "0193a5e0-0000-7000-8000-00000000a002"

	testHumanAccount = "0193a5e0-0000-7000-8000-00000000b001"
)

type dbPools struct{ db *store.DB }

func (p dbPools) Get(context.Context, string, string) (*store.DB, error) { return p.db, nil }

// testWorkspaceID is the id of the test workspace. Workspace ids are
// UUIDs, and events carry them.
const testWorkspaceID = "0193a5e0-0000-7000-8000-0000000000c1"

// testEnv is an API backed by a real, migrated workspace database with one
// human and one agent.
type testEnv struct {
	api   *API
	db    *store.DB
	clock *domaintest.FixedClock
	ids   *domaintest.SequentialIDs
	dsn   string // of the workspace database
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	ctx := context.Background()
	dsn := storetest.NewDatabase(t)
	db, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(db.Close)
	if _, err := db.Migrate(ctx, store.WorkspaceMigrations); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	clock := domaintest.NewFixedClock(time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC))
	err = db.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.InsertActor(ctx, store.Actor{ID: testHumanID, Kind: "human", AccountID: testHumanAccount, DisplayName: "Ada", Status: "active"}, clock.Now()); err != nil {
			return err
		}
		return tx.InsertActor(ctx, store.Actor{ID: testAgentID, Kind: "agent", DisplayName: "Triage bot", Status: "active"}, clock.Now())
	})
	if err != nil {
		t.Fatalf("insert actors: %v", err)
	}
	env := &testEnv{db: db, clock: clock, ids: &domaintest.SequentialIDs{}, dsn: dsn}
	env.api = New(Options{
		Messages: echoMessages{},
		Routing:  WorkspaceRouting{DefaultSlug: "acme"},
		Directory: fakeDirectory{
			"acme":                     {WorkspaceRoute: store.WorkspaceRoute{ID: testWorkspaceID, Slug: "acme"}, Status: "active"},
			"role:" + testHumanAccount: {Status: "member"},
		},
		Pools: dbPools{db: db},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
		Clock: clock,
		IDs:   env.ids,
	})
	env.api.observe = checkContract(t)
	return env
}

func (e *testEnv) issue(t *testing.T, actor, onBehalfOf string, scopes ...string) string {
	t.Helper()
	tok, err := auth.IssueToken(context.Background(), e.db, e.clock, e.ids, auth.IssueTokenRequest{
		ActorID: actor, OnBehalfOfID: onBehalfOf, Scopes: scopes, TTL: time.Hour,
	})
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	return tok.Token
}

func (e *testEnv) get(path, authorization string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func TestMe_ReturnsTheTokensActorScopesAndOnBehalfOf(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, testHumanID, "items:read", "items:propose")

	rec := env.get("/v1/me", "Bearer "+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := meJSON{
		Actor:      ActorJSON{ID: testAgentID, Kind: "agent", DisplayName: "Triage bot"},
		OnBehalfOf: &ActorJSON{ID: testHumanID, Kind: "human", DisplayName: "Ada"},
		Scopes:     []string{"items:read", "items:propose"},
	}
	if got.Actor != want.Actor || got.OnBehalfOf == nil || *got.OnBehalfOf != *want.OnBehalfOf || len(got.Scopes) != 2 {
		t.Fatalf("me = %+v, want %+v", got, want)
	}
}

func TestMe_ActingForItselfHasNoOnBehalfOf(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, "")

	rec := env.get("/v1/me", "bearer "+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if _, ok := got["on_behalf_of"]; ok {
		t.Fatalf("body = %s, want no on_behalf_of", rec.Body)
	}
}

func TestMe_RejectsMissingAndInvalidCredentials(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, testHumanID, "items:read")

	tests := []struct {
		name          string
		authorization string
		advance       time.Duration
	}{
		{name: "no header"},
		{name: "basic scheme", authorization: "Basic " + token},
		{name: "empty bearer", authorization: "Bearer "},
		{name: "unknown token", authorization: "Bearer mbt_not-a-real-token"},
		{name: "expired token", authorization: "Bearer " + token, advance: time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env.clock.Advance(tt.advance)
			rec := env.get("/v1/me", tt.authorization)
			assertProblem(t, rec, http.StatusUnauthorized, "problem.unauthorized")
			want := `Bearer realm="meadowboard", resource_metadata="https://example.com/.well-known/oauth-protected-resource/v1"`
			if got := rec.Header().Get("WWW-Authenticate"); got != want {
				t.Fatalf("WWW-Authenticate = %q", got)
			}
		})
	}
}

func TestIssueToken_RecordsAnEventWithoutTheSecret(t *testing.T) {
	env := newTestEnv(t)
	token := env.issue(t, testAgentID, testHumanID, "items:read")

	events, err := env.db.EventsAfter(context.Background(), 0, 10)
	if err != nil {
		t.Fatalf("EventsAfter: %v", err)
	}
	if len(events) != 1 || events[0].Type != "token.issued" || events[0].ActorID != testAgentID || events[0].OnBehalfOfID != testHumanID {
		t.Fatalf("events = %+v, want one token.issued by the agent for the human", events)
	}
	if strings.Contains(string(events[0].Payload), token[len(auth.TokenPrefix):]) {
		t.Fatal("token.issued payload contains the token")
	}
}

func TestMe_ReturnsRoleAndAutonomy(t *testing.T) {
	env := newTestEnv(t)
	env.withAgentClient(t, "items:read")
	rec := env.get("/v1/me", "Bearer "+env.issue(t, testAgentID, testHumanID, "items:read"))
	var got meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	if got.Role != "member" || got.AutonomyLevel == nil || *got.AutonomyLevel != "propose" {
		t.Fatalf("me = %s, want role member and autonomy_level propose", rec.Body)
	}
}

func TestMe_SessionHasEveryScope(t *testing.T) {
	env := newTestEnv(t)
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: env.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{
		Actor:        store.Actor{ID: testHumanID, Kind: "human", DisplayName: "Ada"},
		OnBehalfOfID: testHumanID, Role: "admin", AllScopes: true,
	})
	rec := httptest.NewRecorder()
	env.api.getMe(rec, req.WithContext(ctx))
	var got meJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Role != "admin" || got.AutonomyLevel != nil || len(got.Scopes) != len(auth.Scopes) {
		t.Fatalf("me = %s, want role admin, no autonomy_level and all %d scopes", rec.Body, len(auth.Scopes))
	}
}
