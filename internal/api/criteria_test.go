package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/meadowboard/server/internal/store"
)

const (
	criterion1 = "0193a5e0-0000-7000-8000-00000000f801"
	criterion2 = "0193a5e0-0000-7000-8000-00000000f802"
)

func TestCriteria(t *testing.T) {
	env := newItemsEnv(t)
	grace := env.colleague(t)
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	if got := env.item(t, item1).Item.Criteria; got == nil || len(got) != 0 {
		t.Fatalf("new item criteria = %#v, want []", got)
	}

	decodeResult(t, env.send(t, "addCriterion", map[string]any{"criterion_id": criterion1, "item_id": item1, "text": " Tests pass "}))
	decodeResult(t, env.send(t, "addCriterion", map[string]any{"criterion_id": criterion2, "item_id": item1, "text": "Docs updated"}))
	want := []store.Criterion{{ID: criterion1, Text: "Tests pass"}, {ID: criterion2, Text: "Docs updated"}}
	if got := env.item(t, item1).Item.Criteria; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("criteria = %v", got)
	}
	var p struct {
		Changes struct {
			Criteria map[string]struct{ From, To any } `json:"criteria"`
		} `json:"changes"`
		Version int64 `json:"version"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if c := p.Changes.Criteria[criterion2]; c.From != nil || fmt.Sprint(c.To) != "map[met:false text:Docs updated]" || p.Version != 3 {
		t.Fatalf("payload = %+v", p)
	}
	assertProblem(t, env.send(t, "addCriterion", map[string]any{"criterion_id": criterion1, "item_id": item1, "text": "again"}), 400, "mutation.id_conflict")
	assertProblem(t, env.send(t, "addCriterion", map[string]any{"criterion_id": criterion1, "item_id": item1, "text": "  "}), 400, "mutation.args_invalid")

	// Grace marks the first met; the same change again records nothing.
	decodeResult(t, env.sendAs(t, grace, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": criterion1, "fields": map[string]any{"met": true}}))
	seq := env.lastEvent(t, "item.updated").Seq
	decodeResult(t, env.sendAs(t, grace, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": criterion1, "fields": map[string]any{"met": true}}))
	if env.lastEvent(t, "item.updated").Seq != seq {
		t.Fatal("an unchanged criterion recorded an event")
	}
	// Editing the other criterion from version 3 does not conflict; the
	// same one does.
	if res := decodeResult(t, env.send(t, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": criterion2, "fields": map[string]any{"text": "Docs"}}, 3)); res.Status != "applied" {
		t.Fatalf("other criterion = %+v", res)
	}
	res := decodeResult(t, env.send(t, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": criterion1, "fields": map[string]any{"text": "All tests pass"}}, 3))
	if res.Status != "conflict" {
		t.Fatalf("same criterion = %+v", res)
	}
	assertProblem(t, env.send(t, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": item2, "fields": map[string]any{"met": true}}), 404, "criterion.not_found")
	assertProblem(t, env.send(t, "updateCriterion", map[string]any{"item_id": item1, "criterion_id": criterion1, "fields": map[string]any{}}), 400, "mutation.args_invalid")

	decodeResult(t, env.send(t, "removeCriterion", map[string]any{"item_id": item1, "criterion_id": criterion2}))
	want = []store.Criterion{{ID: criterion1, Text: "Tests pass", Met: true}}
	if got := env.item(t, item1).Item.Criteria; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("after remove = %v", got)
	}
	seq = env.lastEvent(t, "item.updated").Seq
	decodeResult(t, env.send(t, "removeCriterion", map[string]any{"item_id": item1, "criterion_id": criterion2}))
	if env.lastEvent(t, "item.updated").Seq != seq {
		t.Fatal("removing a missing criterion recorded an event")
	}

	for i := 1; i < 50; i++ {
		decodeResult(t, env.send(t, "addCriterion", map[string]any{"criterion_id": fmt.Sprintf("0193a5e0-0000-7000-8000-0000000f%04d", i), "item_id": item1, "text": "c"}))
	}
	assertProblem(t, env.send(t, "addCriterion", map[string]any{"criterion_id": criterion2, "item_id": item1, "text": "one too many"}), 422, "item.criteria_limit")
}

func TestCriteria_AgentBelowAutonomyProposes(t *testing.T) {
	env := newProposalsEnv(t)
	res := decodeResult(t, env.as(t, env.agent, "addCriterion", map[string]any{"criterion_id": criterion1, "item_id": item1, "text": "Tests pass"}))
	if res.Status != "proposed" || len(env.item(t, item1).Item.Criteria) != 0 {
		t.Fatalf("result = %+v", res)
	}
}
