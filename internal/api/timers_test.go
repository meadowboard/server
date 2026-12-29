package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type timerResponse struct {
	Timer *struct {
		ItemID    string    `json:"item_id"`
		StartedAt time.Time `json:"started_at"`
	} `json:"timer"`
}

// timerItem returns the item the caller's timer runs on, or "".
func (e *itemsEnv) timerItem(t *testing.T, token string) string {
	t.Helper()
	var out timerResponse
	if code := e.getJSON(t, "/v1/timer", token, &out); code != http.StatusOK {
		t.Fatalf("GET /v1/timer = %d", code)
	}
	if out.Timer == nil {
		return ""
	}
	return out.Timer.ItemID
}

func stopArgs(worklogID, itemID string) map[string]any {
	return map[string]any{"worklog_id": worklogID, "item_id": itemID, "spent_on": "2027-01-04", "note": " Pairing "}
}

// renewToken replaces the test human's token, which expires after an hour.
func (e *proposalsEnv) renewToken(t *testing.T) {
	t.Helper()
	e.token = e.issue(t, testHumanID, "", "projects:write", "projects:read", "items:write", "items:read", "confidential:read")
}

func newTimersEnv(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y"}))
	return env
}

func TestTimers_StartAndStopLogsTheTime(t *testing.T) {
	env := newTimersEnv(t)
	if got := env.timerItem(t, env.token); got != "" {
		t.Fatalf("timer before = %s", got)
	}
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	started := env.lastEvent(t, "timer.started")
	var p struct {
		Timer struct {
			ItemID    string    `json:"item_id"`
			StartedAt time.Time `json:"started_at"`
		} `json:"timer"`
	}
	if json.Unmarshal(started.Payload, &p) != nil || p.Timer.ItemID != item1 || !p.Timer.StartedAt.Equal(env.clock.Now()) || started.Subject.ID != testHumanID {
		t.Fatalf("timer.started = %+v %s", started.Subject, started.Payload)
	}

	// Starting it again neither restarts it nor emits an event.
	env.clock.Advance(80 * time.Minute)
	env.renewToken(t)
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	if env.lastEvent(t, "timer.started").Seq != started.Seq {
		t.Fatal("starting a running timer emitted an event")
	}
	if got := env.timerItem(t, env.token); got != item1 {
		t.Fatalf("timer = %q", got)
	}
	// One timer at a time, and a stop names the item it stops.
	assertProblem(t, env.send(t, "startTimer", map[string]any{"item_id": item2}), 422, "timer.already_running")
	assertProblem(t, env.send(t, "stopTimer", stopArgs(worklog1, item2)), 422, "timer.not_running")

	env.clock.Advance(10*time.Minute + 20*time.Second)
	decodeResult(t, env.send(t, "stopTimer", stopArgs(worklog1, item1)))
	list, _ := env.worklogs(t, env.token, "")
	if len(list.Worklogs) != 1 {
		t.Fatalf("worklogs = %+v", list)
	}
	if w := list.Worklogs[0]; w.ID != worklog1 || w.Minutes != 90 || w.SpentOn != "2027-01-04" || w.Note != "Pairing" || w.SpentByID != testHumanID || w.OnBehalfOfID != nil {
		t.Fatalf("worklog = %+v", w)
	}
	if ev := env.lastEvent(t, "worklog.logged"); ev.Subject.ID != worklog1 {
		t.Fatalf("worklog.logged = %+v", ev.Subject)
	}
	var stopped struct {
		ItemID    string  `json:"item_id"`
		WorklogID *string `json:"worklog_id"`
	}
	if json.Unmarshal(env.lastEvent(t, "timer.stopped").Payload, &stopped) != nil || stopped.ItemID != item1 || stopped.WorklogID == nil || *stopped.WorklogID != worklog1 {
		t.Fatalf("timer.stopped = %+v", stopped)
	}
	if got := env.timerItem(t, env.token); got != "" {
		t.Fatalf("timer after = %s", got)
	}
	// A second device stopping it too doesn't log the time twice.
	assertProblem(t, env.send(t, "stopTimer", stopArgs(worklog2, item1)), 422, "timer.not_running")
}

func TestTimers_Discard(t *testing.T) {
	env := newTimersEnv(t)
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	// Another item's timer isn't discarded.
	decodeResult(t, env.send(t, "discardTimer", map[string]any{"item_id": item2}))
	if got := env.timerItem(t, env.token); got != item1 {
		t.Fatalf("timer = %q", got)
	}

	// Forgotten for longer than a worklog holds: only discarding is left.
	env.clock.Advance(24*time.Hour + time.Minute)
	env.renewToken(t)
	assertProblem(t, env.send(t, "stopTimer", stopArgs(worklog1, item1)), 422, "timer.too_long")
	decodeResult(t, env.send(t, "discardTimer", map[string]any{"item_id": item1}))
	ev := env.lastEvent(t, "timer.stopped")
	var stopped map[string]any
	if json.Unmarshal(ev.Payload, &stopped) != nil || stopped["item_id"] != item1 || stopped["worklog_id"] != nil {
		t.Fatalf("timer.stopped = %s", ev.Payload)
	}
	decodeResult(t, env.send(t, "discardTimer", map[string]any{"item_id": item1}))
	if env.lastEvent(t, "timer.stopped").Seq != ev.Seq {
		t.Fatal("discarding again emitted an event")
	}
	if list, _ := env.worklogs(t, env.token, ""); len(list.Worklogs) != 0 || env.timerItem(t, env.token) != "" {
		t.Fatalf("after discarding: %+v", list)
	}
}

func TestTimers_Rejections(t *testing.T) {
	env := newTimersEnv(t)
	assertProblem(t, env.send(t, "startTimer", map[string]any{"item_id": item3}), 404, "item.not_found")
	decodeResult(t, env.send(t, "logWork", map[string]any{"worklog_id": worklog1, "item_id": item1, "minutes": 60, "spent_on": "2027-01-04"}))
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	assertProblem(t, env.send(t, "stopTimer", stopArgs(worklog1, item1)), 400, "mutation.id_conflict")
	bad := stopArgs(worklog2, item1)
	bad["spent_on"] = "2027-02-30"
	assertProblem(t, env.send(t, "stopTimer", bad), 400, "mutation.args_invalid")

	decodeResult(t, env.send(t, "archiveProject", map[string]any{"project_id": newProject}))
	assertProblem(t, env.send(t, "stopTimer", stopArgs(worklog2, item1)), 400, "project.archived")
	assertProblem(t, env.send(t, "startTimer", map[string]any{"item_id": item2}), 400, "project.archived")
	decodeResult(t, env.send(t, "discardTimer", map[string]any{"item_id": item1}))
	if got := env.timerItem(t, env.token); got != "" {
		t.Fatalf("timer = %s", got)
	}
}

// An agent controls the timer of the person it acts for, whatever its
// autonomy level, and the time is the person's.
func TestTimers_AgentControlsItsPrincipalsTimer(t *testing.T) {
	env := newTimersEnv(t)
	if res := decodeResult(t, env.as(t, env.agent, "startTimer", map[string]any{"item_id": item1})); res.Status != "applied" {
		t.Fatalf("startTimer = %+v", res)
	}
	if person, agent := env.timerItem(t, env.token), env.timerItem(t, env.agent); person != item1 || agent != item1 {
		t.Fatalf("timer = %q for the person, %q for the agent", person, agent)
	}
	env.clock.Advance(30 * time.Minute)
	decodeResult(t, env.as(t, env.agent, "stopTimer", stopArgs(worklog1, item1)))
	list, _ := env.worklogs(t, env.token, "")
	if len(list.Worklogs) != 1 || list.Worklogs[0].Minutes != 30 || list.Worklogs[0].SpentByID != testHumanID || list.Worklogs[0].ActorID != testAgentID {
		t.Fatalf("worklogs = %+v", list)
	}
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	decodeResult(t, env.as(t, env.agent, "discardTimer", map[string]any{"item_id": item1}))
	if got := env.timerItem(t, env.token); got != "" {
		t.Fatalf("timer = %s", got)
	}

	// An agent that can't see the person's item learns nothing about it and
	// doesn't replace the timer.
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item2, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item2}))
	if got := env.timerItem(t, env.agent); got != "" {
		t.Fatalf("the agent sees a timer on %s", got)
	}
	assertProblem(t, env.as(t, env.agent, "startTimer", map[string]any{"item_id": item1}), 422, "timer.already_running")
	if got := env.timerItem(t, env.token); got != item2 {
		t.Fatalf("timer = %q", got)
	}
}

func TestTimers_ArePrivate(t *testing.T) {
	env := newTimersEnv(t)
	reviewer := env.issue(t, reviewerID, "", "items:read", "items:write", "members:read", "confidential:read")
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	decodeResult(t, env.send(t, "startTimer", map[string]any{"item_id": item1}))
	if got := env.timerItem(t, reviewer); got != "" {
		t.Fatalf("someone else sees the timer on %s", got)
	}
	countStarted := func(token string) int {
		n := 0
		for _, typ := range env.feedTypes(t, token, testHumanID) {
			if typ == "timer.started" {
				n++
			}
		}
		return n
	}
	if own, other := countStarted(env.token), countStarted(reviewer); own != 1 || other != 0 {
		t.Fatalf("timer.started: %d for the person, %d for an admin", own, other)
	}
	// Two people can work on the same item.
	decodeResult(t, env.sendAs(t, reviewer, "startTimer", map[string]any{"item_id": item1}))

	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "member"}
	// Once the reviewer can't see the item, their timer no longer runs and
	// makes room for another.
	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	if got := env.timerItem(t, reviewer); got != "" {
		t.Fatalf("timer on a hidden item = %s", got)
	}
	assertProblem(t, env.sendAs(t, reviewer, "stopTimer", stopArgs(worklog1, item1)), 404, "item.not_found")
	decodeResult(t, env.sendAs(t, reviewer, "startTimer", map[string]any{"item_id": item2}))
	if got := env.timerItem(t, reviewer); got != item2 {
		t.Fatalf("timer = %q", got)
	}

	// Deleting the item ends the timers on it.
	decodeResult(t, env.send(t, "deleteItem", map[string]any{"item_id": item1}))
	if got := env.timerItem(t, env.token); got != "" {
		t.Fatalf("timer on a deleted item = %s", got)
	}
}
