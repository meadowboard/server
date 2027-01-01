package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/events"
	"github.com/meadowboard/server/internal/mutate"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/store/storetest"
)

const (
	erase1 = "0193a5e0-0000-7000-8000-00000000fc01"
	erase2 = "0193a5e0-0000-7000-8000-00000000fc02"
	erase3 = "0193a5e0-0000-7000-8000-00000000fc03"
	erase4 = "0193a5e0-0000-7000-8000-00000000fc04"
	// canary is in every text of the content the tests erase.
	canary = "xyzzy"
)

func TestEraseItem_LeavesNoTextInTheDatabase(t *testing.T) {
	env := newProposalsEnv(t)
	env.withApps(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:read", "comments:write", "attachments:write", "confidential:read")
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write", "comments:read", "comments:write")
	agent := env.issue(t, testAgentID, testHumanID, "items:read", "items:write", "comments:write")

	// The item starts as an agent's proposal with evidence, edited on
	// approval.
	text := func(s string) string { return canary + " " + s }
	env.n++
	proposed := decodeResult(t, env.mutate(t, agent, map[string]any{"client_mutation_id": mutationID(env.n), "name": "createItem", "version": 1,
		"args":     map[string]any{"item_id": erase1, "project_id": newProject, "title": text("title"), "body_md": text("body")},
		"evidence": map[string]any{"commits": []map[string]any{{"sha": "abcdef1", "message": text("commit")}}}}))
	decodeResult(t, env.sendAs(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": proposed.ProposalID, "note_md": text("note"),
		"args": map[string]any{"item_id": erase1, "project_id": newProject, "title": text("edited title"), "body_md": text("body")}}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": erase1, "fields": map[string]any{"title": text("second title"), "body_md": text("second body")}}))
	decodeResult(t, env.send(t, "addCriterion", map[string]any{"item_id": erase1, "criterion_id": erase2, "text": text("criterion")}))
	decodeResult(t, env.send(t, "setCustomFieldValue", map[string]any{"item_id": erase1, "app": filesApp, "key": "path", "value": text("path")}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": erase2, "item_id": erase1, "body_md": text("comment [@Grace](mention:" + reviewerID + ")")}))
	decodeResult(t, env.send(t, "editComment", map[string]any{"comment_id": erase2, "body_md": text("edited comment")}))
	decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": erase2}))
	decodeResult(t, env.send(t, "addAttachment", map[string]any{"attachment_id": erase3, "item_id": erase1, "url": "https://example.org/" + canary, "name": text("file")}))
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": erase4, "item_id": erase1, "minutes": 5, "spent_on": "2027-01-04", "note": text("worklog")}))
	rejected := decodeResult(t, env.as(t, agent, "updateItemFields", map[string]any{"item_id": erase1, "fields": map[string]any{"title": text("third title")}}))
	decodeResult(t, env.sendAs(t, env.reviewer, "rejectProposal", map[string]any{"proposal_id": rejected.ProposalID, "reason_md": text("reason")}))
	// A conflict, whose stored result carries the current title. The
	// colleague's change is what it conflicts with.
	decodeResult(t, env.sendAs(t, env.reviewer, "updateItemFields", map[string]any{"item_id": erase1, "fields": map[string]any{"title": text("Grace's title")}}))
	if res := decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": erase1, "fields": map[string]any{"title": "mine"}}, 1)); res.Status != "conflict" {
		t.Fatalf("conflicting edit = %+v", res)
	}
	conflicting := env.n
	export := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", `{"include_events":true}`))
	env.buildExports(t)
	if n := env.countEvents(t, "notification.created"); n == 0 {
		t.Fatal("the comment notified nobody, so the test doesn't cover copies in notifications")
	}

	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseItem", map[string]any{"item_id": erase1}), "item.not_deleted")
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": erase1}))
	if len(storetest.TablesWith(t, env.dsn, canary)) == 0 {
		t.Fatal("no text to erase: the test finds nothing")
	}
	head := env.lastEvent(t, "item.deleted").Seq
	before := storetest.EventsWithoutText(t, env.dsn, head)

	wantRejected(t, env.asSession(t, testHumanID, "member", "eraseItem", map[string]any{"item_id": erase1}), "permission.denied")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseItem", map[string]any{"item_id": item2}), "item.not_found")
	assertProblem(t, env.send(t, "eraseItem", map[string]any{"item_id": erase1}), http.StatusForbidden, "permission.denied")
	assertProblem(t, env.as(t, agent, "eraseItem", map[string]any{"item_id": erase1}), http.StatusForbidden, "permission.denied")

	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseItem", map[string]any{"item_id": erase1}))
	if found := storetest.TablesWith(t, env.dsn, canary); len(found) != 0 {
		t.Fatalf("text left in %v", found)
	}
	after := storetest.EventsWithoutText(t, env.dsn, head)
	if len(before) != len(after) {
		t.Fatalf("events = %d, want %d", len(after), len(before))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("event changed:\n%s\n%s", before[i], after[i])
		}
	}
	ev := env.lastEvent(t, "item.erased")
	if ev.ActorID != testHumanID || ev.Subject.ID != erase1 || ev.Subject.ProjectID != newProject {
		t.Fatalf("item.erased = %+v", ev)
	}
	if job := decodeJob(t, env.get("/v1/exports/"+export.ID, "Bearer "+env.token)); job.Status != "expired" {
		t.Fatalf("export made before = %+v", job)
	}
	again := decodeResult(t, env.mutate(t, env.token, map[string]any{"client_mutation_id": mutationID(conflicting), "name": "updateItemFields", "version": 1,
		"args": map[string]any{"item_id": erase1, "fields": map[string]any{"title": "mine"}}, "base": map[string]any{"item_version": 1}}))
	if again.Status != "conflict" || strings.Contains(string(again.Current), "title") || !strings.Contains(string(again.Current), "version") {
		t.Fatalf("resent conflict = %+v %s", again, again.Current)
	}

	// Members get the erasure like the deletion; erasing again does nothing.
	got, _ := env.feed(t, env.reviewer, 100)
	if last := got[len(got)-1]; last != "item.erased "+erase1 {
		t.Fatalf("the reviewer's last event = %s", last)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseItem", map[string]any{"item_id": erase1}))
	if n := env.countEvents(t, "item.erased"); n != 1 {
		t.Fatalf("item.erased events = %d, want 1", n)
	}
}

func TestEraseItem_OfAConfidentialItemStaysWithAdmins(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": erase1, "project_id": newProject, "title": "Secret", "confidential": true}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": erase1}))
	wantApplied(t, env.asSession(t, testHumanID, "owner", "eraseItem", map[string]any{"item_id": erase1}))
	got, _ := env.feed(t, env.reviewer, 100)
	for _, e := range got {
		if strings.HasSuffix(e, erase1) {
			t.Fatalf("a member received %s about a confidential item", e)
		}
	}
	env.setRole(reviewerAccount, "admin")
	if got, _ = env.feed(t, env.reviewer, 100); got[len(got)-1] != "item.erased "+erase1 {
		t.Fatalf("an admin's last event = %s", got[len(got)-1])
	}
}

func TestEraseComment_ShowsAsErasedInTheTimeline(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:read", "comments:write")
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write", "comments:read", "comments:write")
	agent := env.issue(t, testAgentID, testHumanID, "items:read", "items:write", "comments:write")
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": erase1, "item_id": item1, "body_md": "The password is " + canary}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": erase2, "item_id": item1, "parent_comment_id": erase1, "body_md": "Please remove it"}))
	res := decodeResult(t, env.as(t, agent, "addComment", map[string]any{"comment_id": erase3, "item_id": item1, "body_md": "Another " + canary}))
	decodeResult(t, env.sendAs(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseComment", map[string]any{"comment_id": erase1}), "comment.not_deleted")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseComment", map[string]any{"comment_id": erase4}), "comment.not_found")
	for _, id := range []string{erase1, erase3} {
		// Grace deletes the agent's comment as an admin.
		env.setRole(reviewerAccount, "admin")
		decodeResult(t, env.sendAs(t, env.reviewer, "deleteComment", map[string]any{"comment_id": id}))
		wantRejected(t, env.asSession(t, testHumanID, "member", "eraseComment", map[string]any{"comment_id": id}), "permission.denied")
		wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseComment", map[string]any{"comment_id": id}))
	}
	if found := storetest.TablesWith(t, env.dsn, canary); len(found) != 0 {
		t.Fatalf("text left in %v", found)
	}

	var timeline struct {
		Events []struct {
			Type     string  `json:"type"`
			ErasedAt *string `json:"erased_at"`
			Subject  struct {
				ID     string `json:"id"`
				ItemID string `json:"item_id"`
			} `json:"subject"`
			Payload struct {
				Comment struct {
					BodyMD string `json:"body_md"`
				} `json:"comment"`
			} `json:"payload"`
		} `json:"events"`
	}
	if code := env.getJSON(t, "/v1/items/"+item1+"/events", env.token, &timeline); code != http.StatusOK {
		t.Fatalf("timeline = %d", code)
	}
	seen := map[string]bool{}
	for _, e := range timeline.Events {
		if e.Type == "comment.erased" && e.Subject.ItemID != item1 {
			t.Fatalf("comment.erased = %+v", e)
		}
		if e.Type != "comment.created" {
			continue
		}
		seen[e.Subject.ID] = true
		if erased := e.Subject.ID != erase2; erased != (e.ErasedAt != nil) || erased != (e.Payload.Comment.BodyMD == "") {
			t.Fatalf("comment.created = %+v", e)
		}
	}
	if !seen[erase1] || !seen[erase2] {
		t.Fatalf("timeline = %+v", timeline)
	}
}

func TestEraseContent_CoversImportedHistory(t *testing.T) {
	src := newProposalsEnv(t)
	src.token = src.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:read", "comments:write", "confidential:read")
	decodeResult(t, src.send(t, "createItem", map[string]any{"item_id": erase1, "project_id": newProject, "title": canary}))
	decodeResult(t, src.send(t, "addComment", map[string]any{"comment_id": erase2, "item_id": erase1, "body_md": canary}))
	decodeResult(t, src.send(t, "editComment", map[string]any{"comment_id": erase2, "body_md": canary + " again"}))
	job := decodeJob(t, src.postJSON(t, src.token, "/v1/exports", `{"include_events":true}`))
	src.buildExports(t)
	job = decodeJob(t, src.get("/v1/exports/"+job.ID, "Bearer "+src.token))
	doc := src.download(t, *job.DownloadURL, false).Body.Bytes()

	dst := &proposalsEnv{itemsEnv: &itemsEnv{testEnv: newTestEnv(t), n: 500}}
	imported := dst.startImport(t, "", doc, nil)
	dst.runImports(t)
	if got := dst.importJob(t, imported.ID); got.Status != "done" {
		t.Fatalf("import = %+v", got)
	}
	dst.token = dst.issue(t, testHumanID, "", "projects:read", "items:read", "items:write", "comments:read", "comments:write", "confidential:read")
	if found := strings.Join(storetest.TablesWith(t, dst.dsn, canary), " "); !strings.Contains(found, "imported_events") {
		t.Fatalf("no imported history to erase: %s", found)
	}
	decodeResult(t, dst.send(t, "deleteItem", map[string]any{"item_id": erase1}))
	wantApplied(t, dst.asSession(t, testHumanID, "owner", "eraseItem", map[string]any{"item_id": erase1}))
	if found := storetest.TablesWith(t, dst.dsn, canary); len(found) != 0 {
		t.Fatalf("text left in %v", found)
	}
}

func TestFinishExport_RefusesADocumentReadBeforeAnErasure(t *testing.T) {
	env := newProposalsEnv(t)
	job := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", `{}`))
	readAt := env.headSeq(t)
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	wantApplied(t, env.asSession(t, testHumanID, "owner", "eraseItem", map[string]any{"item_id": item1}))
	err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		return tx.FinishExport(t.Context(), job.ID, readAt, nil, []byte("old"), env.clock.Now(), env.clock.Now())
	})
	if err == nil || !strings.Contains(err.Error(), store.ErrExportOutdated.Error()) {
		t.Fatalf("FinishExport = %v, want ErrExportOutdated", err)
	}
	// The worker reads the workspace again and finishes.
	env.buildExports(t)
	if got := decodeJob(t, env.get("/v1/exports/"+job.ID, "Bearer "+env.token)); got.Status != "ready" || got.Counts["items"] != 0 {
		t.Fatalf("export = %+v", got)
	}
}

// adminGet calls a handler as Ada, with a session and the given role, and
// decodes the response into out.
func (e *proposalsEnv) adminGet(t *testing.T, role, target string, handler http.HandlerFunc, out any) int {
	t.Helper()
	actor, err := e.db.GetActor(t.Context(), testHumanID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, target, nil)
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: testHumanID, Role: role, AllScopes: true})
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(ctx))
	if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
		t.Fatalf("%s = %d %s", target, rec.Code, rec.Body)
	}
	return rec.Code
}

func (e *proposalsEnv) erasureHolds(t *testing.T, role string) (int, []erasureHoldJSON) {
	t.Helper()
	var out struct {
		Holds []erasureHoldJSON `json:"holds"`
	}
	code := e.adminGet(t, role, "/v1/erasure-holds", e.api.listErasureHolds, &out)
	return code, out.Holds
}

func (e *proposalsEnv) deletedContent(t *testing.T, role, query string) (int, []deletedContentJSON, *string) {
	t.Helper()
	var out struct {
		DeletedContent []deletedContentJSON `json:"deleted_content"`
		NextCursor     *string              `json:"next_cursor"`
	}
	code := e.adminGet(t, role, "/v1/deleted-content"+query, e.api.listDeletedContent, &out)
	return code, out.DeletedContent, out.NextCursor
}

func TestSetErasureHold_BlocksErasing(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read", "items:write", "comments:read", "comments:write")
	hold := func(role, project string, held bool) mutate.Result {
		return env.asSession(t, testHumanID, role, "setErasureHold", map[string]any{"project_id": project, "held": held})
	}
	erase := func(name, key, id string) mutate.Result {
		return env.asSession(t, testHumanID, "owner", name, map[string]any{key: id})
	}
	wantRejected(t, hold("admin", newProject, true), "permission.denied")
	wantRejected(t, hold("owner", erase4, true), "project.not_found")
	assertProblem(t, env.send(t, "setErasureHold", map[string]any{"project_id": newProject, "held": true}), http.StatusForbidden, "permission.denied")
	wantApplied(t, hold("owner", newProject, true))
	wantApplied(t, hold("owner", newProject, true))
	if n := env.countEvents(t, "project.erasure_hold_changed"); n != 1 {
		t.Fatalf("hold events = %d, want 1", n)
	}
	if ev := env.lastEvent(t, "project.erasure_hold_changed"); ev.Visibility != store.VisibilityAdmins || ev.Subject.ID != newProject || string(ev.Payload) != `{"held": true}` {
		t.Fatalf("event = %+v %s", ev, ev.Payload)
	}
	if code, holds := env.erasureHolds(t, "admin"); code != http.StatusOK || len(holds) != 1 || holds[0].ProjectID != newProject || holds[0].HeldBy != testHumanID {
		t.Fatalf("holds = %d %+v", code, holds)
	}
	if code, _ := env.erasureHolds(t, "member"); code != http.StatusForbidden {
		t.Fatalf("a member listing holds = %d, want 403", code)
	}

	// Deleting still works. Content that was moved away is held too, as are
	// comments written before the move or after it.
	other := erase4
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": other, "key": "OTH", "name": "Other"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": erase1, "project_id": newProject, "title": "Moves away"}))
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": erase1, "project_id": other}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": erase2, "item_id": erase1, "body_md": "After the move"}))
	decodeResult(t, env.send(t, "deleteComment", map[string]any{"comment_id": erase2}))
	wantRejected(t, erase("eraseComment", "comment_id", erase2), "erasure.held")
	for _, id := range []string{erase1, item1} {
		decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": id}))
		wantRejected(t, erase("eraseItem", "item_id", id), "erasure.held")
	}
	// Content that was never in the project isn't held.
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": erase3, "project_id": other, "title": "Elsewhere"}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": erase3}))
	wantApplied(t, erase("eraseItem", "item_id", erase3))

	wantRejected(t, hold("admin", newProject, false), "permission.denied")
	wantApplied(t, hold("owner", newProject, false))
	wantApplied(t, erase("eraseComment", "comment_id", erase2))
	wantApplied(t, erase("eraseItem", "item_id", item1))
	if _, holds := env.erasureHolds(t, "owner"); len(holds) != 0 {
		t.Fatalf("holds after releasing = %+v", holds)
	}
}

func TestListDeletedContent(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read", "items:write", "comments:read", "comments:write")
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write", "comments:read", "comments:write")
	other := erase4
	decodeResult(t, env.send(t, "createProject", map[string]any{"project_id": other, "key": "OTH", "name": "Other"}))
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": erase1, "project_id": newProject, "title": "First title"}))
	decodeResult(t, env.send(t, "updateItemFields", map[string]any{"item_id": erase1, "fields": map[string]any{"title": "Last title"}}))
	decodeResult(t, env.send(t, "moveItem", map[string]any{"item_id": erase1, "project_id": other}))
	reference := "OTH-" + strconv.Itoa(env.item(t, erase1).Item.Number)
	// A comment deleted before its item is covered by the item; one on an
	// item that still exists is listed.
	decodeResult(t, env.sendAs(t, env.reviewer, "addComment", map[string]any{"comment_id": erase2, "item_id": erase1, "body_md": "Gone with the item"}))
	decodeResult(t, env.sendAs(t, env.reviewer, "deleteComment", map[string]any{"comment_id": erase2}))
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": erase1}))
	decodeResult(t, env.sendAs(t, env.reviewer, "addComment", map[string]any{"comment_id": erase3, "item_id": item1, "body_md": "Hidden text"}))
	decodeResult(t, env.sendAs(t, env.reviewer, "deleteComment", map[string]any{"comment_id": erase3}))
	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": true}))

	code, list, next := env.deletedContent(t, "admin", "")
	if code != http.StatusOK || len(list) != 2 || next != nil {
		t.Fatalf("list = %d %+v", code, list)
	}
	comment, item := list[0], list[1]
	if comment.Kind != "comment" || comment.ID != erase3 || comment.ItemID == nil || *comment.ItemID != item1 || comment.Title != nil ||
		comment.Reference != "WEB-1" || comment.AuthorID != reviewerID || comment.DeletedBy != reviewerID || comment.ErasedAt != nil || !comment.Held {
		t.Fatalf("comment = %+v", comment)
	}
	if item.Kind != "item" || item.ID != erase1 || item.ItemID != nil || item.Title == nil || *item.Title != "Last title" || item.Reference != reference ||
		item.ProjectID != other || item.AuthorID != testHumanID || !item.Held {
		t.Fatalf("item = %+v, want reference %s", item, reference)
	}

	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": false}))
	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseItem", map[string]any{"item_id": erase1}))
	for query, want := range map[string][]string{
		"?erased=true":                         {erase1},
		"?erased=false":                        {erase3},
		"?author_id=" + reviewerID:             {erase3},
		"?project_id=" + other:                 {erase1},
		"?project_id=" + erase3:                nil,
		"?erased=true&author_id=" + reviewerID: nil,
	} {
		_, list, _ := env.deletedContent(t, "owner", query)
		var ids []string
		for _, d := range list {
			ids = append(ids, d.ID)
		}
		if !slices.Equal(ids, want) {
			t.Errorf("%s = %v, want %v", query, ids, want)
		}
	}
	_, list, _ = env.deletedContent(t, "owner", "?erased=true")
	if d := list[0]; d.Title != nil || d.ErasedAt == nil || d.ErasedBy == nil || *d.ErasedBy != testHumanID || d.Held {
		t.Fatalf("erased item = %+v", d)
	}
	_, page, next := env.deletedContent(t, "owner", "?limit=1")
	if len(page) != 1 || page[0].ID != erase3 || next == nil {
		t.Fatalf("first page = %+v %v", page, next)
	}
	if _, page, next = env.deletedContent(t, "owner", "?limit=1&cursor="+*next); len(page) != 1 || page[0].ID != erase1 || next != nil {
		t.Fatalf("second page = %+v %v", page, next)
	}
	for query, want := range map[string]int{"?erased=maybe": 400, "?author_id=x": 400, "?cursor=x": 400} {
		if code, _, _ := env.deletedContent(t, "owner", query); code != want {
			t.Errorf("%s = %d, want %d", query, code, want)
		}
	}
	if code, _, _ := env.deletedContent(t, "member", ""); code != http.StatusForbidden {
		t.Errorf("a member's list = %d, want 403", code)
	}
}

func TestErasePerson(t *testing.T) {
	env := newSignInEnv(t)
	env.setRole(testHumanAccount, "owner")
	join := func(invitation, email string) string {
		t.Helper()
		wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invitation, "email": email, "role": "member"}))
		env.requestCode(t, email, "")
		rec := env.do(http.MethodPost, "/v1/auth/email-code/verify", `{"email":"`+email+`","code":"`+env.lastCode(t)+`"}`, "", "")
		var me meJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("join = %d %s", rec.Code, rec.Body)
		}
		return me.Actor.ID
	}
	erase := func(role, id string) mutate.Result {
		return env.asSession(t, testHumanID, role, "erasePerson", map[string]any{"actor_id": id})
	}
	const email = canary + "@example.com"
	person := join(invite1, email)
	wantApplied(t, env.asSession(t, person, "member", "createView", map[string]any{"view_id": erase1, "name": canary + "'s view", "description": canary,
		"scope": map[string]any{"kind": "workspace"}}))
	wantApplied(t, env.asSession(t, person, "member", "updateView", map[string]any{"view_id": erase1, "fields": map[string]any{"name": canary + " again"}}))
	wantApplied(t, env.asSession(t, person, "member", "setPreferences", map[string]any{"preferences": map[string]any{"theme": "dark"}}))
	wantApplied(t, env.asSession(t, person, "member", "createItem", map[string]any{"item_id": erase2, "project_id": newProject, "title": "Their work"}))
	export := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", `{}`))
	env.buildExports(t)

	wantRejected(t, erase("owner", person), "member.still_member")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "removeMember", map[string]any{"actor_id": person}))
	// Invited again, but not back yet.
	wantApplied(t, env.asSession(t, testHumanID, "admin", "inviteMember", map[string]any{"invitation_id": invite2, "email": strings.ToUpper(email), "role": "guest"}))
	wantRejected(t, erase("member", person), "permission.denied")
	wantRejected(t, erase("owner", testAgentID), "actor.not_found")
	wantRejected(t, erase("owner", erase4), "actor.not_found")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": true}))
	wantRejected(t, erase("owner", person), "erasure.held")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": false}))
	before, err := env.db.GetActor(t.Context(), person)
	if err != nil || !strings.Contains(before.DisplayName, canary) || before.AccountID == "" {
		t.Fatalf("actor before = %+v, %v", before, err)
	}
	head := env.headSeq(t)
	rows := storetest.EventsWithoutText(t, env.dsn, head)

	wantApplied(t, erase("admin", person))
	for _, text := range []string{canary, strings.ToUpper(canary), before.AccountID} {
		if found := storetest.TablesWith(t, env.dsn, text); len(found) != 0 {
			t.Errorf("%s left in %v", text, found)
		}
	}
	if !slices.Equal(rows, storetest.EventsWithoutText(t, env.dsn, head)) {
		t.Error("the erasure changed more than payloads")
	}
	if _, ok := env.api.opts.Directory.(fakeDirectory)["erased:"+before.AccountID]; !ok {
		t.Error("the control plane didn't erase the account")
	}
	after, err := env.db.GetActor(t.Context(), person)
	if err != nil || !after.Erased || after.DisplayName != "msg:actor.erased_name" || after.Status != "disabled" || after.AccountID != "" {
		t.Fatalf("actor after = %+v, %v", after, err)
	}
	ev := env.lastEvent(t, "actor.erased")
	if ev.ActorID != testHumanID || ev.Subject.ID != person || !strings.Contains(string(ev.Payload), `"erased": true`) {
		t.Fatalf("actor.erased = %+v %s", ev, ev.Payload)
	}
	if job := decodeJob(t, env.get("/v1/exports/"+export.ID, "Bearer "+env.token)); job.Status != "expired" {
		t.Fatalf("export = %+v", job)
	}
	if env.item(t, erase2).Item.Title != "Their work" {
		t.Fatal("their work is gone")
	}
	// Guests hold the name too, so they get the event.
	env.setRole(reviewerAccount, "guest")
	if got, _ := env.feed(t, env.reviewer, 200); !slices.Contains(got, "actor.erased "+person) {
		t.Fatalf("a guest's feed = %v", got)
	}
	wantApplied(t, erase("owner", person))
	if n := env.countEvents(t, "actor.erased"); n != 1 {
		t.Fatalf("actor.erased events = %d, want 1", n)
	}

	// Coming back makes a new person.
	delete(env.accounts.accounts, email)
	if again := join(invite3, email); again == person {
		t.Fatal("the erased actor came back")
	}
}

func TestErasePerson_FinishesWhenTheControlPlaneIsBack(t *testing.T) {
	env := newProposalsEnv(t)
	env.setRole(testHumanAccount, "owner")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "removeMember", map[string]any{"actor_id": reviewerID}))
	dir := env.api.opts.Directory.(fakeDirectory)
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		if err := tx.ErasePerson(t.Context(), reviewerID, "", "Erased", env.clock.Now()); err != nil {
			return err
		}
		_, err := tx.AppendEvent(t.Context(), store.NewEvent{ID: erase1, Type: "actor.erased", SchemaVersion: 1, ActorID: testHumanID, OnBehalfOfID: testHumanID,
			Subject: store.Subject{Kind: "actor", ID: reviewerID}, Payload: json.RawMessage(`{}`), OccurredAt: env.clock.Now(), Outbox: []string{store.ControlPlaneTarget}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	dir["down"] = store.WorkspaceBySlug{}
	if err := events.ApplyMemberChanges(t.Context(), env.db, dir, testWorkspaceID, env.clock.Now()); err == nil {
		t.Fatal("applied while the control plane is down")
	}
	if a, err := env.db.GetActor(t.Context(), reviewerID); err != nil || a.AccountID != reviewerAccount {
		t.Fatalf("actor = %+v, %v: the account is still needed", a, err)
	}
	delete(dir, "down")
	if err := events.ApplyMemberChanges(t.Context(), env.db, dir, testWorkspaceID, env.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, ok := dir["erased:"+reviewerAccount]; !ok {
		t.Fatal("the account wasn't erased")
	}
	if a, err := env.db.GetActor(t.Context(), reviewerID); err != nil || a.AccountID != "" {
		t.Fatalf("actor = %+v, %v", a, err)
	}
}

func TestEraseDocumentAndProjectUpdate_LeaveNoTextInTheDatabase(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read")
	env.reviewer = env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	text := func(s string) string { return canary + " " + s }

	// A document with two versions, and a conflicting edit whose stored
	// result carries the current text.
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": erase1, "project_id": newProject, "title": text("title"), "body_md": text("body")}))
	decodeResult(t, env.sendAs(t, env.reviewer, "updateDocument", map[string]any{"document_id": erase1, "expected_version": 1,
		"fields": map[string]any{"title": text("second title"), "body_md": text("second body")}}))
	if res := decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": erase1, "expected_version": 1,
		"fields": map[string]any{"title": "mine"}})); res.Status != "conflict" {
		t.Fatalf("conflicting edit = %+v", res)
	}
	conflicting := env.n
	decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": erase2, "project_id": newProject, "health": "at_risk", "body_md": text("update")}))
	export := decodeJob(t, env.postJSON(t, env.token, "/v1/exports", `{"include_events":true}`))
	env.buildExports(t)

	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseDocument", map[string]any{"document_id": erase1}), "document.not_deleted")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseProjectUpdate", map[string]any{"update_id": erase2}), "project_update.not_deleted")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseDocument", map[string]any{"document_id": erase3}), "document.not_found")
	wantRejected(t, env.asSession(t, testHumanID, "admin", "eraseProjectUpdate", map[string]any{"update_id": erase3}), "project_update.not_found")
	decodeResult(t, env.send(t, "deleteDocument", map[string]any{"document_id": erase1}))
	decodeResult(t, env.send(t, "deleteProjectUpdate", map[string]any{"update_id": erase2}))
	if len(storetest.TablesWith(t, env.dsn, canary)) == 0 {
		t.Fatal("no text to erase: the test finds nothing")
	}
	head := env.lastEvent(t, "project_update.deleted").Seq
	before := storetest.EventsWithoutText(t, env.dsn, head)

	wantRejected(t, env.asSession(t, testHumanID, "member", "eraseDocument", map[string]any{"document_id": erase1}), "permission.denied")
	assertProblem(t, env.send(t, "eraseProjectUpdate", map[string]any{"update_id": erase2}), http.StatusForbidden, "permission.denied")

	// A hold keeps both.
	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": true}))
	wantRejected(t, env.asSession(t, testHumanID, "owner", "eraseDocument", map[string]any{"document_id": erase1}), "erasure.held")
	wantRejected(t, env.asSession(t, testHumanID, "owner", "eraseProjectUpdate", map[string]any{"update_id": erase2}), "erasure.held")
	wantApplied(t, env.asSession(t, testHumanID, "owner", "setErasureHold", map[string]any{"project_id": newProject, "held": false}))

	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseDocument", map[string]any{"document_id": erase1}))
	if found := storetest.TablesWith(t, env.dsn, canary); len(found) == 0 {
		t.Fatal("the update's text went with the document's")
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseProjectUpdate", map[string]any{"update_id": erase2}))
	if found := storetest.TablesWith(t, env.dsn, canary); len(found) != 0 {
		t.Fatalf("text left in %v", found)
	}
	after := storetest.EventsWithoutText(t, env.dsn, head)
	if len(before) != len(after) {
		t.Fatalf("events = %d, want %d", len(after), len(before))
	}
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("event changed:\n%s\n%s", before[i], after[i])
		}
	}
	for _, want := range []struct{ eventType, id string }{{"document.erased", erase1}, {"project_update.erased", erase2}} {
		ev := env.lastEvent(t, want.eventType)
		if ev.ActorID != testHumanID || ev.Subject.ID != want.id || ev.Subject.ProjectID != newProject {
			t.Fatalf("%s = %+v", want.eventType, ev)
		}
	}
	if job := decodeJob(t, env.get("/v1/exports/"+export.ID, "Bearer "+env.token)); job.Status != "expired" {
		t.Fatalf("export made before = %+v", job)
	}
	again := decodeResult(t, env.mutate(t, env.token, map[string]any{"client_mutation_id": mutationID(conflicting), "name": "updateDocument", "version": 1,
		"args": map[string]any{"document_id": erase1, "expected_version": 1, "fields": map[string]any{"title": "mine"}}}))
	if again.Status != "conflict" || strings.Contains(string(again.Current), "title") || !strings.Contains(string(again.Current), "version") {
		t.Fatalf("resent conflict = %+v %s", again, again.Current)
	}

	// Members get the erasure; erasing again does nothing.
	got, _ := env.feed(t, env.reviewer, 100)
	if last := got[len(got)-1]; last != "project_update.erased "+erase2 {
		t.Fatalf("the reviewer's last event = %s", last)
	}
	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseDocument", map[string]any{"document_id": erase1}))
	if n := env.countEvents(t, "document.erased"); n != 1 {
		t.Fatalf("document.erased events = %d, want 1", n)
	}
}

func TestListDeletedContent_DocumentsAndProjectUpdates(t *testing.T) {
	env := newProposalsEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read")
	env.reviewer = env.issue(t, reviewerID, "", "projects:read", "projects:write", "items:read")
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": erase1, "project_id": newProject, "title": "First title", "body_md": "Body"}))
	decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": erase1, "expected_version": 1, "fields": map[string]any{"title": "Last title"}}))
	decodeResult(t, env.send(t, "updateDocument", map[string]any{"document_id": erase1, "expected_version": 2, "fields": map[string]any{"body_md": "New body"}}))
	decodeResult(t, env.send(t, "deleteDocument", map[string]any{"document_id": erase1}))
	decodeResult(t, env.sendAs(t, env.reviewer, "postProjectUpdate", map[string]any{"update_id": erase2, "project_id": newProject, "health": "on_track", "body_md": "Hidden text"}))
	decodeResult(t, env.sendAs(t, env.reviewer, "deleteProjectUpdate", map[string]any{"update_id": erase2}))
	// What still exists isn't listed.
	decodeResult(t, env.send(t, "createDocument", map[string]any{"document_id": erase3, "project_id": newProject, "title": "Kept"}))

	code, list, _ := env.deletedContent(t, "admin", "")
	if code != http.StatusOK || len(list) != 2 {
		t.Fatalf("list = %d %+v", code, list)
	}
	update, doc := list[0], list[1]
	if update.Kind != "project_update" || update.ID != erase2 || update.ItemID != nil || update.Title != nil || update.Reference != "WEB" ||
		update.ProjectID != newProject || update.AuthorID != reviewerID || update.DeletedBy != reviewerID || update.ErasedAt != nil || update.Held {
		t.Fatalf("update = %+v", update)
	}
	if doc.Kind != "document" || doc.ID != erase1 || doc.ItemID != nil || doc.Title == nil || *doc.Title != "Last title" || doc.Reference != "WEB" ||
		doc.AuthorID != testHumanID || doc.DeletedBy != testHumanID {
		t.Fatalf("document = %+v", doc)
	}

	wantApplied(t, env.asSession(t, testHumanID, "admin", "eraseDocument", map[string]any{"document_id": erase1}))
	_, list, _ = env.deletedContent(t, "owner", "?erased=true")
	if len(list) != 1 || list[0].ID != erase1 || list[0].Title != nil || list[0].ErasedAt == nil {
		t.Fatalf("erased = %+v", list)
	}
	if _, list, _ = env.deletedContent(t, "owner", "?author_id="+reviewerID); len(list) != 1 || list[0].ID != erase2 {
		t.Fatalf("by the reviewer = %+v", list)
	}
}
