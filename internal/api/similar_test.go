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

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/models"
)

// wordEmbedder embeds a text as the counts of a few words, so tests can
// tell what is close to what.
type wordEmbedder struct {
	calls [][]string
	err   error
}

var embedWords = []string{"login", "payment", "export"}

func (f *wordEmbedder) Embed(_ context.Context, _ models.Provider, texts []string) ([][]float32, error) {
	f.calls = append(f.calls, texts)
	if f.err != nil {
		return nil, f.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, len(embedWords))
		for j, w := range embedWords {
			v[j] = float32(strings.Count(strings.ToLower(t), w))
		}
		out[i] = v
	}
	return out, nil
}

const (
	similarLogin   = "0193a5e0-0000-7000-8000-00000000f501"
	similarLogin2  = "0193a5e0-0000-7000-8000-00000000f502"
	similarHidden  = "0193a5e0-0000-7000-8000-00000000f503"
	similarPayment = "0193a5e0-0000-7000-8000-00000000f504"
)

type similarResult struct {
	Results []struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
		Score float64 `json:"score"`
	} `json:"results"`
	Model string `json:"model"`
}

func (e *providersEnv) similar(t *testing.T, token, body string) (*httptest.ResponseRecorder, []string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/search/similar", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	var out similarResult
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	var ids []string
	for _, r := range out.Results {
		ids = append(ids, r.Item.ID)
	}
	return rec, ids
}

func TestSimilarItems(t *testing.T) {
	env := newProvidersEnv(t)
	embedder := &wordEmbedder{}
	env.api.opts.Embedder = embedder
	for _, it := range []map[string]any{
		{"item_id": similarLogin, "project_id": newProject, "title": "Login fails", "body_md": "The login page shows an error"},
		{"item_id": similarLogin2, "project_id": newProject, "title": "Login is slow"},
		{"item_id": similarHidden, "project_id": newProject, "title": "Login bypass", "confidential": true},
		{"item_id": similarPayment, "project_id": newProject, "title": "Payment declined"},
	} {
		decodeResult(t, env.send(t, "createItem", it))
	}
	run := func() {
		t.Helper()
		job := &events.ItemEmbedder{Embedder: embedder, Now: env.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
		if err := job.EmbedWorkspace(t.Context(), testWorkspaceID, env.db); err != nil {
			t.Fatal(err)
		}
	}

	// Without an embedding provider, there is nothing to search with.
	rec, _ := env.similar(t, env.token, `{"text":"login"}`)
	assertProblem(t, rec, http.StatusConflict, "search.embeddings_unavailable")
	if rec := env.call(t, "admin", http.MethodPut, "/v1/model-providers/embeddings",
		`{"kind":"openai_compatible","base_url":"https://api.example.org/v1","model":"words-v1"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	// Until items are embedded, neither.
	rec, _ = env.similar(t, env.token, `{"text":"login"}`)
	assertProblem(t, rec, http.StatusConflict, "search.embeddings_unavailable")

	run()
	if len(embedder.calls) != 1 || len(embedder.calls[0]) != 5 {
		t.Fatalf("embedded %v, want the five items in one request", embedder.calls)
	}
	// Text finds the login items, closest first, and only what the caller
	// may see: the agent can't see the confidential item.
	rec, ids := env.similar(t, env.token, `{"text":"login login"}`)
	if rec.Code != http.StatusOK || strings.Join(ids, ",") != similarLogin+","+similarLogin2+","+similarHidden || !strings.Contains(rec.Body.String(), `"model":"words-v1"`) {
		t.Fatalf("similar = %d %s", rec.Code, rec.Body)
	}
	if _, ids := env.similar(t, env.agent, `{"text":"login"}`); strings.Contains(strings.Join(ids, ","), similarHidden) || len(ids) != 2 {
		t.Fatalf("the agent found %v", ids)
	}
	// An item finds the others like it, not itself, from its stored vector.
	calls := len(embedder.calls)
	if _, ids := env.similar(t, env.token, `{"item_id":"`+similarLogin2+`","limit":1}`); len(ids) != 1 || ids[0] == similarLogin2 || len(embedder.calls) != calls {
		t.Fatalf("similar to an item = %v, %d embed calls", ids, len(embedder.calls)-calls)
	}
	// min_score leaves out what is far.
	if _, ids := env.similar(t, env.token, `{"text":"payment","min_score":0.9}`); strings.Join(ids, ",") != similarPayment {
		t.Fatalf("payment = %v", ids)
	}

	// Changing an item's title embeds it again; a change that leaves the
	// text alone doesn't call the provider.
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": similarPayment, "fields": map[string]any{"title": "Export to CSV"}}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": similarLogin, "fields": map[string]any{"priority": 2}}))
	calls = len(embedder.calls)
	run()
	if len(embedder.calls) != calls+1 || len(embedder.calls[calls]) != 1 || embedder.calls[calls][0] != "Export to CSV" {
		t.Fatalf("embedded %v after the changes", embedder.calls[calls:])
	}
	if _, ids := env.similar(t, env.token, `{"text":"export"}`); strings.Join(ids, ",") != similarPayment {
		t.Fatalf("export = %v", ids)
	}

	// A new model makes search wait for the re-embed, which the provider
	// shows as progress.
	if rec := env.call(t, "admin", http.MethodPut, "/v1/model-providers/embeddings",
		`{"kind":"openai_compatible","base_url":"https://api.example.org/v1","model":"words-v2"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body)
	}
	if p := env.list(t)["embeddings"]; p == nil || p.Reembed == nil || p.Reembed.Done != 0 || p.Reembed.Total != 5 {
		t.Fatalf("provider = %+v", p)
	}
	rec, _ = env.similar(t, env.token, `{"text":"login"}`)
	assertProblem(t, rec, http.StatusConflict, "search.embeddings_unavailable")
	run()
	if p := env.list(t)["embeddings"]; p.Reembed != nil {
		t.Fatalf("re-embed still running: %+v", p.Reembed)
	}
	if rec, ids := env.similar(t, env.token, `{"text":"login"}`); rec.Code != http.StatusOK || len(ids) != 3 {
		t.Fatalf("after the re-embed = %d %s", rec.Code, rec.Body)
	}

	// Bad requests.
	for _, body := range []string{`{}`, `{"text":"a","item_id":"` + similarLogin + `"}`, `{"text":""}`, `{"text":"a","limit":51}`, `{"text":"a","min_score":2}`} {
		if rec, _ := env.similar(t, env.token, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	rec, _ = env.similar(t, env.agent, `{"item_id":"`+similarHidden+`"}`)
	assertProblem(t, rec, http.StatusNotFound, "item.not_found")
}
