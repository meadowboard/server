package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
)

// asAdmin calls an import endpoint as a workspace owner signed in with a
// session.
func (e *testEnv) asAdmin(t *testing.T, method, path, contentType string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(context.Background(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	handler := e.api.createImport
	if method == http.MethodGet {
		handler = e.api.getImport
		req.SetPathValue("importId", path[strings.LastIndex(path, "/")+1:])
	}
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: "owner", AllScopes: true})
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(ctx))
	e.api.observe(req, rec.Code, rec.Header(), rec.Body.Bytes())
	return rec
}

func (e *testEnv) runImports(t *testing.T) {
	t.Helper()
	r := &events.ImportRunner{IDs: e.ids, Now: e.clock.Now, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := r.WorkWorkspace(t.Context(), e.db); err != nil {
		t.Fatal(err)
	}
}

func (e *testEnv) importJob(t *testing.T, id string) importJobJSON {
	t.Helper()
	rec := e.asAdmin(t, http.MethodGet, "/v1/imports/"+id, "", nil)
	var j importJobJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("get import = %d %s", rec.Code, rec.Body)
	}
	return j
}

// startImport uploads a document and returns the job.
func (e *testEnv) startImport(t *testing.T, query string, doc []byte, actorMap map[string]string) importJobJSON {
	t.Helper()
	contentType, body := "application/json", doc
	if actorMap != nil {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		part, _ := mw.CreateFormFile("document", "export.json")
		_, _ = part.Write(doc)
		raw, _ := json.Marshal(actorMap)
		_ = mw.WriteField("actor_map", string(raw))
		_ = mw.Close()
		contentType, body = mw.FormDataContentType(), buf.Bytes()
	}
	rec := e.asAdmin(t, http.MethodPost, "/v1/imports"+query, contentType, body)
	var j importJobJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil || rec.Code != http.StatusAccepted || j.Status != "validating" {
		t.Fatalf("create import = %d %s", rec.Code, rec.Body)
	}
	return j
}

// exportDocument exports what the test human can see, with events when
// asked.
func (e *proposalsEnv) exportDocument(t *testing.T, withEvents ...bool) []byte {
	t.Helper()
	body := `{}`
	if len(withEvents) == 1 && withEvents[0] {
		body = `{"include_events":true}`
	}
	job := decodeJob(t, e.postJSON(t, e.token, "/v1/exports", body))
	e.buildExports(t)
	ready := decodeJob(t, e.get("/v1/exports/"+job.ID, "Bearer "+e.token))
	rec := e.download(t, *ready.DownloadURL, false)
	if rec.Code != http.StatusOK {
		t.Fatalf("download = %d", rec.Code)
	}
	return rec.Body.Bytes()
}

var volatileFields = regexp.MustCompile(`"(exported_at|seq)":[^,]*,|"source":\{[^}]*\},`)

// sourceData builds a workspace with a project icon, dates and state, links, comments, a label, a cycle, a
// child item, a confidential item, comment reactions, a reply, a pending proposal, a project update,
// an item template, an initiative, an edited document, a worklog and a project link.
func sourceData(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "comments:write", "comments:read", "confidential:read")
	const label, cycle = "0193a5e0-0000-7000-8000-00000000f901", "0193a5e0-0000-7000-8000-00000000f902"
	for _, m := range []struct {
		name string
		args map[string]any
	}{
		{"updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"icon": "🌱", "starts_on": "2027-01-04", "target_on": "2027-06-30", "state": "planned", "estimate_scale": "fibonacci"}}},
		{"createLabel", map[string]any{"label_id": "0193a5e0-0000-7000-8000-00000000f9a1", "project_id": newProject, "name": "Type", "color": "gray"}},
		{"createLabel", map[string]any{"label_id": label, "project_id": newProject, "name": "Bug", "color": "red", "description": "Something is broken.",
			"parent_label_id": "0193a5e0-0000-7000-8000-00000000f9a1"}},
		{"createCycle", map[string]any{"cycle_id": cycle, "project_id": newProject, "name": "C1", "starts_on": "2027-01-04", "ends_on": "2027-01-15", "goal": "Ship the importer."}},
		{"createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "Child", "parent_item_id": item1, "label_ids": []string{label}, "cycle_id": cycle}},
		{"createItem", map[string]any{"item_id": exportHiddenItem, "project_id": newProject, "title": "Secret", "confidential": true}},
		{"linkItems", map[string]any{"from_item_id": item1, "to_item_id": item2, "kind": "blocks"}},
		{"addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f903", "item_id": item1, "body_md": "Looks good"}},
		{"addReaction", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f903", "emoji": "🎉"}},
		{"addReaction", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f903", "emoji": "👍"}},
		{"addComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f907", "item_id": item1, "parent_comment_id": "0193a5e0-0000-7000-8000-00000000f903", "body_md": "Agreed"}},
		{"resolveComment", map[string]any{"comment_id": "0193a5e0-0000-7000-8000-00000000f903"}},
		{"postProjectUpdate", map[string]any{"update_id": "0193a5e0-0000-7000-8000-00000000f904", "project_id": newProject, "health": "at_risk", "body_md": "Sign-in slips a week."}},
		{"createItemTemplate", map[string]any{"item_template_id": "0193a5e0-0000-7000-8000-00000000f905", "project_id": newProject, "name": "Bug report", "title": "Bug:", "priority": 2, "estimate": 3, "label_ids": []string{label}, "status_id": env.statuses["todo"], "assignee_actor_id": testHumanID}},
		{"createInitiative", map[string]any{"initiative_id": "0193a5e0-0000-7000-8000-00000000f906", "name": "Launch", "status": "active", "lead_actor_id": testHumanID, "target_on": "2027-06-30"}},
		{"addInitiativeProject", map[string]any{"initiative_id": "0193a5e0-0000-7000-8000-00000000f906", "project_id": newProject}},
		{"createDocument", map[string]any{"document_id": "0193a5e0-0000-7000-8000-00000000f908", "project_id": newProject, "title": "Launch plan", "body_md": "Beta first."}},
		{"updateDocument", map[string]any{"document_id": "0193a5e0-0000-7000-8000-00000000f908", "fields": map[string]any{"body_md": "Beta first, then GA."}}},
		{"addProjectLink", map[string]any{"link_id": "0193a5e0-0000-7000-8000-00000000f90a", "project_id": newProject, "url": "https://example.com/designs", "title": "Designs"}},
		{"logWork", map[string]any{"worklog_id": "0193a5e0-0000-7000-8000-00000000f909", "item_id": item1, "minutes": 95, "spent_on": "2027-01-05", "note": "Review"}},
	} {
		decodeResult(t, env.send(t, m.name, m.args))
	}
	if res := env.asSession(t, testHumanID, "owner", "addProjectMember", map[string]any{"project_id": newProject, "actor_id": reviewerID}); res.Status != "applied" {
		t.Fatalf("addProjectMember = %+v", res)
	}
	// A proposal by the agent, which the reviewer hasn't decided.
	if res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1)); res.Status != "proposed" {
		t.Fatalf("proposal = %+v", res)
	}
	return env
}

func TestImports_RoundTrip(t *testing.T) {
	src := sourceData(t)
	doc := src.exportDocument(t)

	// The target workspace knows the same people.
	dst := newTestEnv(t)
	if err := dst.db.InTx(t.Context(), func(tx *store.Tx) error {
		return tx.InsertActor(t.Context(), store.Actor{ID: reviewerID, Kind: "human", AccountID: reviewerAccount, DisplayName: "Grace", Status: "active"}, dst.clock.Now())
	}); err != nil {
		t.Fatal(err)
	}

	// A dry run writes nothing and says what it would write.
	dry := dst.startImport(t, "?dry_run=true", doc, nil)
	dst.runImports(t)
	if got := dst.importJob(t, dry.ID); got.Status != "done" || !got.DryRun || got.Counts["items"] != 3 || got.Counts["comments"] != 2 ||
		got.Counts["proposals"] != 1 || got.Counts["project_updates"] != 1 || got.Counts["item_templates"] != 1 || got.Counts["initiatives"] != 1 || got.Counts["documents"] != 1 || got.Counts["worklogs"] != 1 || got.Counts["project_links"] != 1 || got.Counts["actors"] != 0 || got.FinishedAt == nil {
		t.Fatalf("dry run = %+v", got)
	}
	if _, err := dst.db.GetProject(t.Context(), store.Viewer{ActorID: testHumanID, Role: "owner", AllScopes: true, Now: dst.clock.Now()}, newProject); err == nil {
		t.Fatal("the dry run wrote the project")
	}

	job := dst.startImport(t, "", doc, nil)
	dst.runImports(t)
	got := dst.importJob(t, job.ID)
	if got.Status != "done" || got.Counts["items"] != 3 || string(got.Problems) != "[]" {
		t.Fatalf("import = %+v %s", got, got.Problems)
	}

	// Exporting the target gives the same document.
	again := (&proposalsEnv{itemsEnv: &itemsEnv{testEnv: dst}})
	again.token = dst.issue(t, testHumanID, "", "projects:read", "items:read", "comments:read", "confidential:read")
	src.token = src.issue(t, testHumanID, "", "projects:read", "items:read", "comments:read", "confidential:read")
	want := volatileFields.ReplaceAll(src.exportDocument(t), nil)
	if out := volatileFields.ReplaceAll(again.exportDocument(t), nil); !bytes.Equal(out, want) {
		t.Fatalf("round trip differs:\n%s\nwant\n%s", out, want)
	}

	// Every write was an ordinary creation event naming the import, with
	// a payload that matches the spec, and import.completed came last.
	evs, err := dst.db.EventsAfter(t.Context(), 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := spec.Mutations()
	var types []string
	for _, e := range evs {
		if e.ImportID != job.ID {
			continue
		}
		types = append(types, e.Type)
		if err := catalog.ValidateEventPayload(e.Type, e.Payload); err != nil {
			t.Fatalf("%s payload %s: %v", e.Type, e.Payload, err)
		}
	}
	for _, typ := range []string{"project.created", "label.created", "cycle.created", "item.created", "comment.created", "comment.reaction_added", "item.link_added", "proposal.created", "project_update.posted", "item_template.created", "initiative.created", "initiative.project_added"} {
		if !slices.Contains(types, typ) {
			t.Fatalf("no %s in %v", typ, types)
		}
	}
	if types[len(types)-1] != "import.completed" {
		t.Fatalf("last event = %s", types[len(types)-1])
	}

	// Importing the same document again conflicts.
	conflict := dst.startImport(t, "", doc, nil)
	dst.runImports(t)
	if got := dst.importJob(t, conflict.ID); got.Status != "failed" || !strings.Contains(string(got.Problems), `"import.id_conflict"`) ||
		!strings.Contains(string(got.Problems), `"import.project_key_taken"`) {
		t.Fatalf("conflict = %+v %s", got, got.Problems)
	}
}

func TestImports_MapsAndCreatesActors(t *testing.T) {
	src := sourceData(t)
	doc := src.exportDocument(t)
	dst := newTestEnv(t)
	// The reviewer is unknown here; the agent is mapped to the human.
	job := dst.startImport(t, "", doc, map[string]string{testAgentID: testHumanID})
	dst.runImports(t)
	if got := dst.importJob(t, job.ID); got.Status != "failed" || !strings.Contains(string(got.Problems), `"import.actor_map_invalid"`) {
		t.Fatalf("mapping an agent to a human = %+v %s", got, got.Problems)
	}

	job = dst.startImport(t, "", doc, map[string]string{})
	dst.runImports(t)
	if got := dst.importJob(t, job.ID); got.Status != "done" || got.Counts["actors"] != 1 {
		t.Fatalf("import = %+v %s", got, got.Problems)
	}
	grace, err := dst.db.GetActor(t.Context(), reviewerID)
	if err != nil || grace.Status != "disabled" || grace.Kind != "human" || grace.AccountID != "" || grace.DisplayName != "Grace" {
		t.Fatalf("reviewer = %+v, %v", grace, err)
	}
}

func TestImports_ReportsProblems(t *testing.T) {
	dst := newTestEnv(t)
	for _, tt := range []struct {
		name, doc, reason, pointer string
	}{
		{"not JSON", `{`, "import.invalid", ""},
		{"other format", `{"format":"other","format_version":1}`, "import.format_unknown", "/format"},
		{"incomplete", `{"format":"meadowboard.export","format_version":1}`, "import.invalid", "/actors"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			job := dst.startImport(t, "", []byte(tt.doc), nil)
			dst.runImports(t)
			got := dst.importJob(t, job.ID)
			var problems []struct {
				ReasonKey string `json:"reason_key"`
				Pointer   string `json:"pointer"`
			}
			_ = json.Unmarshal(got.Problems, &problems)
			if got.Status != "failed" || len(problems) != 1 || problems[0].ReasonKey != tt.reason || problems[0].Pointer != tt.pointer {
				t.Fatalf("job = %+v %s", got, got.Problems)
			}
		})
	}
}

func TestImports_Requests(t *testing.T) {
	env := newTestEnv(t)
	for _, tt := range []struct {
		name, path, contentType, body string
		status                        int
	}{
		{"bad dry_run", "/v1/imports?dry_run=yes", "application/json", "{}", http.StatusBadRequest},
		{"bad id_conflict", "/v1/imports?id_conflict=merge", "application/json", "{}", http.StatusBadRequest},
		{"wrong media type", "/v1/imports", "text/plain", "{}", http.StatusUnsupportedMediaType},
		{"no document part", "/v1/imports", "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"actor_map\"\r\n\r\n{}\r\n--x--\r\n", http.StatusBadRequest},
		{"bad actor map", "/v1/imports", "multipart/form-data; boundary=x", "--x\r\nContent-Disposition: form-data; name=\"actor_map\"\r\n\r\n{\"a\":\"b\"}\r\n--x--\r\n", http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if rec := env.asAdmin(t, http.MethodPost, tt.path, tt.contentType, []byte(tt.body)); rec.Code != tt.status {
				t.Fatalf("status = %d %s", rec.Code, rec.Body)
			}
		})
	}
	if rec := env.asAdmin(t, http.MethodGet, "/v1/imports/0193a5e0-0000-7000-8000-00000000ffff", "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown import = %d", rec.Code)
	}
	// Agents and members can't import.
	token := env.issue(t, testAgentID, testHumanID, "projects:read", "items:read")
	req := httptest.NewRequest(http.MethodPost, "/v1/imports", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	env.api.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("agent import = %d %s", rec.Code, rec.Body)
	}
}

func TestImports_TimelineShowsHistory(t *testing.T) {
	src := sourceData(t)
	doc := src.exportDocument(t, true)
	dst := newTestEnv(t)
	job := dst.startImport(t, "", doc, map[string]string{})
	dst.runImports(t)
	if got := dst.importJob(t, job.ID); got.Status != "done" || got.Counts["events"] == 0 {
		t.Fatalf("import = %+v %s", got, got.Problems)
	}

	type page struct {
		Events []struct {
			Seq      int64  `json:"seq"`
			Type     string `json:"type"`
			ImportID string `json:"import_id"`
			Imported bool   `json:"imported"`
		} `json:"events"`
		NextCursor *string `json:"next_cursor"`
	}
	timeline := func(token string) (types []string, imported []bool) {
		t.Helper()
		path := "/v1/items/" + item1 + "/events?limit=2"
		for range 50 {
			rec := dst.get(path, "Bearer "+token)
			var p page
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != http.StatusOK {
				t.Fatalf("timeline = %d %s", rec.Code, rec.Body)
			}
			for _, e := range p.Events {
				if e.ImportID != job.ID {
					t.Fatalf("event without the import: %+v", e)
				}
				types = append(types, e.Type)
				imported = append(imported, e.Imported)
			}
			if p.NextCursor == nil {
				return types, imported
			}
			path = "/v1/items/" + item1 + "/events?limit=2&cursor=" + *p.NextCursor
		}
		t.Fatal("too many pages")
		return nil, nil
	}

	types, imported := timeline(dst.issue(t, testHumanID, "", "items:read", "comments:read"))
	// The import's own events come first, then the history, newest first.
	first := slices.Index(imported, true)
	if first < 1 || slices.Contains(imported[first:], false) {
		t.Fatalf("order = %v %v", types, imported)
	}
	history := types[first:]
	if history[len(history)-1] != "item.created" || !slices.Contains(history, "comment.created") || !slices.Contains(history, "item.link_added") ||
		!slices.Contains(history, "proposal.created") {
		t.Fatalf("history = %v", history)
	}
	// Without comments:read the imported comment events are hidden too.
	types, _ = timeline(dst.issue(t, testHumanID, "", "items:read"))
	if slices.Contains(types, "comment.created") {
		t.Fatalf("comment events without comments:read: %v", types)
	}
}
