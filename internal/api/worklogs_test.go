package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

const (
	worklog1 = "0193a5e0-0000-7000-8000-00000000fe01"
	worklog2 = "0193a5e0-0000-7000-8000-00000000fe02"
	worklog3 = "0193a5e0-0000-7000-8000-00000000fe03"
)

type worklogsResponse struct {
	Worklogs []struct {
		ID           string  `json:"id"`
		ItemID       string  `json:"item_id"`
		ActorID      string  `json:"actor_id"`
		OnBehalfOfID *string `json:"on_behalf_of_actor_id"`
		SpentByID    string  `json:"spent_by_actor_id"`
		Minutes      int     `json:"minutes"`
		SpentOn      string  `json:"spent_on"`
		Note         string  `json:"note"`
	} `json:"worklogs"`
	TotalMinutes int64   `json:"total_minutes"`
	NextCursor   *string `json:"next_cursor"`
}

func (e *itemsEnv) worklogs(t *testing.T, token, query string) (worklogsResponse, int) {
	t.Helper()
	var out worklogsResponse
	code := e.getJSON(t, "/v1/items/"+item1+"/worklogs"+query, token, &out)
	return out, code
}

func TestWorklogs_LogListAndDelete(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog1, "item_id": item1, "minutes": 90, "spent_on": "2027-01-04", "note": "  Pairing on sign-in "}))
	ev := env.lastEvent(t, "worklog.logged")
	if ev.Subject.ID != worklog1 || ev.Subject.ProjectID != newProject {
		t.Fatalf("event subject = %+v", ev.Subject)
	}
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog2, "item_id": item1, "minutes": 30, "spent_on": "2027-01-05"}))
	env.clock.Advance(time.Minute)
	decodeResult(t, env.sendAs(t, env.reviewer, "logWork", map[string]any{"worklog_id": worklog3, "item_id": item1, "minutes": 15, "spent_on": "2027-01-04"}))

	list, code := env.worklogs(t, env.token, "")
	if code != http.StatusOK || list.TotalMinutes != 135 || len(list.Worklogs) != 3 || list.NextCursor != nil {
		t.Fatalf("list = %d %+v", code, list)
	}
	// The latest day first, then the latest logged.
	if list.Worklogs[0].ID != worklog2 || list.Worklogs[1].ID != worklog3 || list.Worklogs[2].ID != worklog1 {
		t.Fatalf("order = %+v", list.Worklogs)
	}
	first := list.Worklogs[2]
	if first.Minutes != 90 || first.SpentOn != "2027-01-04" || first.Note != "Pairing on sign-in" || first.ActorID != testHumanID || first.OnBehalfOfID != nil || first.ItemID != item1 {
		t.Fatalf("first worklog = %+v", first)
	}

	page, _ := env.worklogs(t, env.token, "?limit=2")
	if len(page.Worklogs) != 2 || page.TotalMinutes != 135 || page.NextCursor == nil {
		t.Fatalf("page = %+v", page)
	}
	rest, _ := env.worklogs(t, env.token, "?limit=2&cursor="+*page.NextCursor)
	if len(rest.Worklogs) != 1 || rest.Worklogs[0].ID != worklog1 || rest.NextCursor != nil {
		t.Fatalf("rest = %+v", rest)
	}

	// Only the person who logged it (or an admin) deletes it.
	assertProblem(t, env.sendAs(t, env.reviewer, "deleteWorklog", map[string]any{"worklog_id": worklog1}), 403, "worklog.not_allowed")
	decodeResult(t, env.sendAs(t, env.reviewer, "deleteWorklog", map[string]any{"worklog_id": worklog3}))
	var payload struct {
		ItemID string `json:"item_id"`
	}
	if ev := env.lastEvent(t, "worklog.deleted"); json.Unmarshal(ev.Payload, &payload) != nil || payload.ItemID != item1 {
		t.Fatalf("deleted payload = %s", ev.Payload)
	}
	if res := decodeResult(t, env.sendAs(t, env.reviewer, "deleteWorklog", map[string]any{"worklog_id": worklog3})); res.Status != "applied" {
		t.Fatalf("second delete = %+v", res)
	}
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.sendAs(t, env.reviewer, "deleteWorklog", map[string]any{"worklog_id": worklog2}))
	if list, _ := env.worklogs(t, env.token, ""); list.TotalMinutes != 90 || len(list.Worklogs) != 1 {
		t.Fatalf("after deletes = %+v", list)
	}

	// Deleting the item deletes its worklogs; deleting one of them later is
	// applied without an event.
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	if _, code := env.worklogs(t, env.token, ""); code != http.StatusNotFound {
		t.Fatalf("worklogs of a deleted item = %d", code)
	}
	if res := decodeResult(t, env.send(t, "deleteWorklog", map[string]any{"worklog_id": worklog1})); res.Status != "applied" {
		t.Fatalf("delete after the item = %+v", res)
	}
}

func TestWorklogs_Rejections(t *testing.T) {
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog1, "item_id": item1, "minutes": 60, "spent_on": "2027-01-04"}))
	args := func(change map[string]any) map[string]any {
		a := map[string]any{"worklog_id": worklog2, "item_id": item1, "minutes": 60, "spent_on": "2027-01-04"}
		for k, v := range change {
			a[k] = v
		}
		return a
	}
	tests := []struct {
		name   string
		args   map[string]any
		status int
		reason string
	}{
		{"no minutes", args(map[string]any{"minutes": 0}), 400, "mutation.args_invalid"},
		{"more than a day", args(map[string]any{"minutes": 1441}), 400, "mutation.args_invalid"},
		{"bad day", args(map[string]any{"spent_on": "2027-02-30"}), 400, "mutation.args_invalid"},
		{"someone else's time", args(map[string]any{"spent_by": reviewerID}), 400, "mutation.args_invalid"},
		{"unknown item", args(map[string]any{"item_id": item2}), 404, "item.not_found"},
		{"id taken", args(map[string]any{"worklog_id": worklog1}), 400, "mutation.id_conflict"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertProblem(t, env.send(t, "logWork", tt.args), tt.status, tt.reason)
		})
	}
	assertProblem(t, env.send(t, "deleteWorklog", map[string]any{"worklog_id": worklog3}), 404, "worklog.not_found")
	assertProblem(t, env.get("/v1/items/not-a-uuid/worklogs", "Bearer "+env.token), http.StatusNotFound, "item.not_found")

	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "logWork", args(nil)), 400, "project.archived")
}

// Worklogs of a confidential item reach only those who can see the item:
// not through the list, the mutations or the event feed.
func TestWorklogs_ConfidentialItemsDontLeak(t *testing.T) {
	env := newProposalsEnv(t)
	reviewer := env.issue(t, reviewerID, "", "items:read", "items:write", "confidential:read")
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog1, "item_id": item1, "minutes": 45, "spent_on": "2027-01-04"}))
	if types := env.feedTypes(t, reviewer, worklog1); len(types) != 1 || types[0] != "worklog.logged" {
		t.Fatalf("feed before = %v", types)
	}
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog2, "item_id": item1, "minutes": 15, "spent_on": "2027-01-05"}))

	if _, code := env.worklogs(t, reviewer, ""); code != http.StatusNotFound {
		t.Fatalf("reviewer lists worklogs: %d", code)
	}
	assertProblem(t, env.sendAs(t, reviewer, "logWork", map[string]any{"worklog_id": worklog3, "item_id": item1, "minutes": 5, "spent_on": "2027-01-05"}), 404, "item.not_found")
	assertProblem(t, env.sendAs(t, reviewer, "deleteWorklog", map[string]any{"worklog_id": worklog2}), 404, "worklog.not_found")
	if types := env.feedTypes(t, reviewer, worklog2); len(types) != 0 {
		t.Fatalf("reviewer's feed has %v", types)
	}
	if list, code := env.worklogs(t, env.token, ""); code != http.StatusOK || list.TotalMinutes != 60 {
		t.Fatalf("creator's list = %d %+v", code, list)
	}
}

// An agent logs its own time or, when asked to, the time of the person it
// acts for. Its autonomy level holds neither back.
func TestWorklogs_AgentLogsItsTimeOrItsPrincipals(t *testing.T) {
	env := newProposalsEnv(t)
	for id, args := range map[string]map[string]any{
		worklog1: {"minutes": 10},
		worklog2: {"minutes": 20, "spent_by": "actor"},
		worklog3: {"minutes": 30, "spent_by": "principal"},
	} {
		args["worklog_id"], args["item_id"], args["spent_on"] = id, item1, "2027-01-04"
		if res := decodeResult(t, env.as(t, env.agent, "logWork", args)); res.Status != "applied" {
			t.Fatalf("logWork = %+v", res)
		}
	}
	list, _ := env.worklogs(t, env.token, "")
	want := map[string]string{worklog1: testAgentID, worklog2: testAgentID, worklog3: testHumanID}
	if len(list.Worklogs) != len(want) {
		t.Fatalf("list = %+v", list)
	}
	for _, w := range list.Worklogs {
		if w.SpentByID != want[w.ID] || w.ActorID != testAgentID || w.OnBehalfOfID == nil || *w.OnBehalfOfID != testHumanID {
			t.Errorf("worklog %s = %+v, want time spent by %s", w.ID, w, want[w.ID])
		}
	}

	// Deleting one is held back like any other change.
	assertProblem(t, env.as(t, env.agent, "deleteWorklog", map[string]any{"worklog_id": worklog3}), 403, "permission.denied")

	// A person's own time is theirs either way.
	const own = "0193a5e0-0000-7000-8000-00000000fe04"
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": own, "item_id": item1, "minutes": 5, "spent_on": "2027-01-05", "spent_by": "principal"}))
	if list, _ := env.worklogs(t, env.token, ""); list.Worklogs[0].ID != own || list.Worklogs[0].SpentByID != testHumanID || list.Worklogs[0].OnBehalfOfID != nil {
		t.Fatalf("own worklog = %+v", list.Worklogs[0])
	}
}
