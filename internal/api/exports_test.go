package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/system"
)

const exportHiddenItem = "0193a5e0-0000-7000-8000-00000000f701"

func (e *proposalsEnv) postJSON(t *testing.T, token, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

func (e *proposalsEnv) buildExports(t *testing.T) {
	t.Helper()
	b := &events.ExportBuilder{IDs: system.UUIDv7{}, ServerVersion: "test", Now: e.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := b.BuildWorkspace(t.Context(), testWorkspaceID, e.db); err != nil {
		t.Fatal(err)
	}
}

func decodeJob(t *testing.T, rec *httptest.ResponseRecorder) exportJobJSON {
	t.Helper()
	var j exportJobJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatalf("job = %d %s", rec.Code, rec.Body)
	}
	return j
}

// download fetches a download URL without credentials.
func (e *proposalsEnv) download(t *testing.T, downloadURL string, gz bool) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, downloadURL, nil)
	if gz {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	e.api.ServeHTTP(rec, req)
	return rec
}

type exportDoc struct {
	Format        string           `json:"format"`
	FormatVersion int              `json:"format_version"`
	Seq           int64            `json:"seq"`
	Items         []map[string]any `json:"items"`
	Projects      []map[string]any `json:"projects"`
	Actors        []map[string]any `json:"actors"`
	Events        *[]struct {
		Type string `json:"type"`
	} `json:"events"`
}

func TestExports_ExportWhatTheCallerSees(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": exportHiddenItem, "project_id": newProject, "title": "Secret", "confidential": true}))

	rec := env.postJSON(t, env.token, "/v1/exports", `{"include_events":true}`)
	job := decodeJob(t, rec)
	if rec.Code != http.StatusAccepted || job.Status != "running" || job.DownloadURL != nil {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if got := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+env.token)); got.Status != "running" {
		t.Fatalf("before building = %+v", got)
	}
	env.buildExports(t)
	ready := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+env.token))
	if ready.Status != "ready" || ready.DownloadURL == nil || ready.Seq == nil || ready.Counts["items"] != 2 || ready.ExpiresAt == nil ||
		!ready.ExpiresAt.Equal(env.clock.Now().Add(7*24*time.Hour)) {
		t.Fatalf("ready = %+v", ready)
	}

	rec = env.download(t, *ready.DownloadURL, false)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), `{"actors":[`) {
		t.Fatalf("download = %d %.200s", rec.Code, rec.Body)
	}
	var doc exportDoc
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Format != "meadowboard.export" || doc.FormatVersion != 1 || doc.Seq != *ready.Seq || len(doc.Items) != 2 || len(doc.Projects) != 1 ||
		doc.Events == nil || len(*doc.Events) == 0 || (*doc.Events)[0].Type != "project.created" {
		t.Fatalf("document = %+v", doc)
	}
	if doc.Items[0]["id"].(string) > doc.Items[1]["id"].(string) {
		t.Fatal("items are not sorted by id")
	}
	// Compressed when the client accepts it, and the same document.
	gzRec := env.download(t, *ready.DownloadURL, true)
	zr, err := gzip.NewReader(bytes.NewReader(gzRec.Body.Bytes()))
	if err != nil || gzRec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip download = %v %v", gzRec.Header(), err)
	}
	if plain, _ := io.ReadAll(zr); !bytes.Equal(plain, rec.Body.Bytes()) {
		t.Fatal("the compressed document differs")
	}

	// Two exports of the same data are identical apart from exported_at,
	// seq and source.
	again := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", `{"include_events":true}`))
	env.buildExports(t)
	second := decodeJob(t, env.get("/v1/exports/"+again.ID, "Bearer "+env.token))
	rec2 := env.download(t, *second.DownloadURL, false)
	strip := func(b []byte) string {
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		delete(m, "exported_at")
		delete(m, "seq")
		delete(m, "source")
		events, _ := m["events"].([]any)
		m["events"] = len(events) // the second export adds export events
		out, _ := json.Marshal(m)
		return string(out)
	}
	if strip(rec.Body.Bytes()) != strip(rec2.Body.Bytes()) {
		t.Fatal("two exports of the same data differ")
	}
}

func TestExports_AccessAndExpiry(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": exportHiddenItem, "project_id": newProject, "title": "Secret", "confidential": true}))

	// An agent needs projects:read and items:read, and sees no
	// confidential item without explicit access.
	wantProblem(t, env.postJSON(t, env.agent, "/v1/exports", ""), http.StatusForbidden, "permission.scope_missing")
	agent := env.issue(t, testAgentID, testHumanID, "projects:read", "items:read")
	wantProblem(t, env.postJSON(t, agent, "/v1/exports", `{"projects":["0193a5e0-0000-7000-8000-00000000ffff"]}`), http.StatusNotFound, "project.not_found")
	job := decodeJob(t, env.postJSON(t, agent, "/v1/exports", `{"projects":["`+newProject+`"]}`))
	env.buildExports(t)
	ready := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+agent))
	if ready.Counts["items"] != 1 || ready.Counts["events"] != 0 {
		t.Fatalf("agent export = %+v", ready)
	}
	rec := env.download(t, *ready.DownloadURL, false)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), exportHiddenItem) || strings.Contains(rec.Body.String(), `"events"`) {
		t.Fatalf("agent download = %d %.300s", rec.Code, rec.Body)
	}

	// Only the caller who started it may read the job.
	wantProblem(t, env.get("/v1/exports/"+job.ID, "Bearer "+env.token), http.StatusNotFound, "export.not_found")
	wantProblem(t, env.get("/v1/exports/not-an-id", "Bearer "+agent), http.StatusNotFound, "export.not_found")
	// A URL with another token, or for another export, doesn't work.
	wantProblem(t, env.download(t, strings.Replace(*ready.DownloadURL, "token=", "token=1", 1), false), http.StatusNotFound, "export.not_found")
	other := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", ""))
	wantProblem(t, env.download(t, strings.Replace(*ready.DownloadURL, job.ID, other.ID, 1), false), http.StatusNotFound, "export.not_found")

	// A download URL works for 24 hours, and the file for 7 days.
	env.clock.Advance(25 * time.Hour)
	wantProblem(t, env.download(t, *ready.DownloadURL, false), http.StatusNotFound, "export.not_found")
	agent = env.issue(t, testAgentID, testHumanID, "projects:read", "items:read")
	fresh := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+agent))
	if rec := env.download(t, *fresh.DownloadURL, false); rec.Code != http.StatusOK {
		t.Fatalf("fresh URL = %d", rec.Code)
	}
	env.clock.Advance(6 * 24 * time.Hour)
	agent = env.issue(t, testAgentID, testHumanID, "projects:read", "items:read")
	if expired := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+agent)); expired.Status != "expired" || expired.DownloadURL != nil {
		t.Fatalf("after 7 days = %+v", expired)
	}
	wantProblem(t, env.download(t, *fresh.DownloadURL, false), http.StatusNotFound, "export.not_found")
	if n, err := env.db.DeleteExpiredExportFiles(t.Context(), env.clock.Now()); err != nil || n != 1 {
		t.Fatalf("deleted %d files, %v", n, err)
	}
}
