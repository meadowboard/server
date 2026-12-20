package api

import (
	"encoding/json"
	"slices"
	"testing"
)

const (
	labelGroup        = "0193a5e0-0000-7000-8000-00000000fa01"
	labelGroupBug     = "0193a5e0-0000-7000-8000-00000000fa02"
	labelGroupFeature = "0193a5e0-0000-7000-8000-00000000fa03"
	labelGroupLoose   = "0193a5e0-0000-7000-8000-00000000fa04"
)

func TestLabelGroups(t *testing.T) {
	env := newItemsEnv(t)
	label := func(id, name string, parent any) {
		t.Helper()
		args := map[string]any{"label_id": id, "project_id": newProject, "name": name, "color": "blue"}
		if parent != nil {
			args["parent_label_id"] = parent
		}
		decodeResult(t, env.send(t, "createLabel", args))
	}
	label(labelGroup, "Type", nil)
	label(labelGroupBug, "Bug", labelGroup)
	label(labelGroupLoose, "Docs", nil)
	parents := func() map[string]*string {
		out := map[string]*string{}
		for _, l := range env.workflow(t).Labels {
			out[l.ID] = l.ParentLabelID
		}
		return out
	}
	if p := parents(); p[labelGroup] != nil || p[labelGroupBug] == nil || *p[labelGroupBug] != labelGroup {
		t.Fatalf("parents = %v", p)
	}

	// Groups are one level deep, in the same project, and never on items.
	assertProblem(t, env.send(t, "createLabel", map[string]any{"label_id": labelGroupFeature, "project_id": newProject, "name": "X", "color": "red",
		"parent_label_id": labelGroupBug}), 422, "label.parent_invalid")
	assertProblem(t, env.send(t, "updateLabel", map[string]any{"label_id": labelGroup, "fields": map[string]any{"parent_label_id": labelGroupLoose}}), 422, "label.parent_invalid")
	assertProblem(t, env.send(t, "updateLabel", map[string]any{"label_id": labelGroupLoose, "fields": map[string]any{"parent_label_id": labelGroupLoose}}), 422, "label.parent_invalid")
	decodeResult(t, env.send(t, "createItem", map[string]any{"item_id": item1, "project_id": newProject, "title": "x"}))
	assertProblem(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelGroup}), 422, "label.is_group")
	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y", "label_ids": []string{labelGroup}}), 422, "label.is_group")

	// Moving a label into a group.
	label(labelGroupFeature, "Feature", nil)
	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelGroupFeature, "fields": map[string]any{"parent_label_id": labelGroup}}))
	ev := env.lastEvent(t, "label.updated")
	var payload struct {
		Changes map[string]struct{ From, To *string } `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &payload)
	if c := payload.Changes["parent_label_id"]; len(payload.Changes) != 1 || c.From != nil || c.To == nil || *c.To != labelGroup {
		t.Fatalf("label.updated = %s", ev.Payload)
	}
	assertProblem(t, env.send(t, "createItem", map[string]any{"item_id": item2, "project_id": newProject, "title": "y",
		"label_ids": []string{labelGroupBug, labelGroupFeature}}), 422, "label.group_conflict")

	// An item carries one label of a group: adding another swaps it.
	decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelGroupBug}))
	decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelGroupLoose}))
	res := decodeResult(t, env.send(t, "addLabel", map[string]any{"item_id": item1, "label_id": labelGroupFeature}))
	ev = env.lastEvent(t, "item.updated")
	var swap struct {
		Changes struct {
			LabelIDs struct{ Added, Removed []string } `json:"label_ids"`
		} `json:"changes"`
	}
	_ = json.Unmarshal(ev.Payload, &swap)
	if ev.Seq != res.Seq || !slices.Equal(swap.Changes.LabelIDs.Added, []string{labelGroupFeature}) || !slices.Equal(swap.Changes.LabelIDs.Removed, []string{labelGroupBug}) {
		t.Fatalf("item.updated = %s", ev.Payload)
	}
	got := slices.Sorted(slices.Values(env.item(t, item1).Item.LabelIDs))
	if want := slices.Sorted(slices.Values([]string{labelGroupFeature, labelGroupLoose})); !slices.Equal(got, want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	// A label on items can't become a group, and a group with labels in it
	// can't be deleted.
	assertProblem(t, env.send(t, "updateLabel", map[string]any{"label_id": labelGroupBug, "fields": map[string]any{"parent_label_id": labelGroupLoose}}), 422, "label.parent_invalid")
	assertProblem(t, env.send(t, "deleteLabel", map[string]any{"label_id": labelGroup}), 422, "label.group_not_empty")

	// Taking a label out of its group.
	decodeResult(t, env.send(t, "updateLabel", map[string]any{"label_id": labelGroupBug, "fields": map[string]any{"parent_label_id": nil}}))
	if p := parents(); p[labelGroupBug] != nil {
		t.Fatalf("parents = %v", p)
	}
}
