package importer

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/export"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	team     = "0193a5e0-0000-7000-8000-000000000001"
	project  = "0193a5e0-0000-7000-8000-000000000002"
	status   = "0193a5e0-0000-7000-8000-000000000003"
	label    = "0193a5e0-0000-7000-8000-000000000004"
	cycle    = "0193a5e0-0000-7000-8000-000000000005"
	release  = "0193a5e0-0000-7000-8000-000000000006"
	item1    = "0193a5e0-0000-7000-8000-000000000007"
	item2    = "0193a5e0-0000-7000-8000-000000000008"
	comment  = "0193a5e0-0000-7000-8000-000000000009"
	attach   = "0193a5e0-0000-7000-8000-00000000000a"
	proposal = "0193a5e0-0000-7000-8000-00000000000b"
	update   = "0193a5e0-0000-7000-8000-00000000000c"
	tmpl     = "0193a5e0-0000-7000-8000-00000000000d"
	goal     = "0193a5e0-0000-7000-8000-00000000000e"
	page     = "0193a5e0-0000-7000-8000-000000000010"
	timelog  = "0193a5e0-0000-7000-8000-000000000011"
	weblink  = "0193a5e0-0000-7000-8000-000000000012"
	human    = "0193a5e0-0000-7000-8000-0000000000a1"
	agent    = "0193a5e0-0000-7000-8000-0000000000a2"
	other    = "0193a5e0-0000-7000-8000-0000000000b1" // a workspace actor
)

func ptr[T any](v T) *T { return &v }

// fixture is a small document that refers to every kind of entity.
func fixture() export.Document {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	item := func(id string, number int, parent *string) wire.Item {
		return wire.Item{ID: id, ProjectID: project, Number: number, Title: "Item", StatusID: status, AssigneeActorID: ptr(agent),
			CycleID: ptr(cycle), ReleaseID: ptr(release), ParentItemID: parent, LabelIDs: []string{label},
			CustomFields: map[string]map[string]any{}, Criteria: []store.Criterion{}, Rank: "a0", Version: 3, CreatedByActorID: human, CreatedAt: at, UpdatedAt: at}
	}
	events := []wire.Event{{Seq: 7, ID: "0193a5e0-0000-7000-8000-0000000000e1", Type: "item.created", SchemaVersion: 1, WorkspaceID: "0193a5e0-0000-7000-8000-0000000000f1",
		OccurredAt: at, Actor: wire.ActorRef{ID: human, Kind: "human"}, Subject: wire.EventSubject{Kind: "item", ID: item1, ProjectID: project},
		Payload: json.RawMessage(`{"item":{"id":"` + item1 + `"}}`)}}
	return export.Document{Format: export.Format, FormatVersion: export.FormatVersion, ExportedAt: at, Seq: 9,
		Source:    export.Source{WorkspaceID: "0193a5e0-0000-7000-8000-0000000000f1"},
		Teams:     []wire.Team{{ID: team, Key: "CORE", Name: "Core", ColorToken: "green", Icon: ptr("🌱"), MemberActorIDs: []string{human}, Version: 1, CreatedAt: at, UpdatedAt: at}},
		Projects:  []wire.Project{{ID: project, Key: "WEB", Name: "Web", Visibility: "workspace", State: "active", EstimateScale: "points", Method: "scrum", LeadActorID: ptr(human), Features: []string{}, TeamID: ptr(team), Version: 2, CreatedAt: at, UpdatedAt: at}},
		Statuses:  []wire.Status{{ID: status, ProjectID: project, Name: ptr("Todo"), Category: "todo", Position: 0, Version: 1}},
		Labels:    []wire.Label{{ID: label, ProjectID: project, Name: "Bug", Color: "red", Version: 1}},
		Cycles:    []wire.Cycle{{ID: cycle, ProjectID: project, Name: "C1", StartsOn: "2026-12-01", EndsOn: "2026-12-14", Version: 1}},
		Releases:  []wire.Release{{ID: release, ProjectID: project, Name: "1.0", Version: 1}},
		Items:     []wire.Item{item(item1, 1, nil), item(item2, 2, ptr(item1))},
		ItemLinks: []wire.ItemLink{{FromItemID: item1, ToItemID: item2, Kind: "blocks"}},
		Comments: []wire.Comment{{ID: comment, ItemID: item1, AuthorActorID: agent, OnBehalfOfActorID: ptr(human), BodyMD: "Hi", CreatedAt: at,
			Reactions: []wire.Reaction{{Emoji: "👍", ActorIDs: []string{human}}}}},
		Attachments:    []wire.Attachment{{ID: attach, ItemID: item1, URL: "https://example.com/a", Name: "a", CreatedByActorID: human, CreatedAt: at}},
		ProjectMembers: []export.ProjectMember{{ProjectID: project, ActorID: human}},
		ItemAccess:     []export.ItemAccess{{ItemID: item2, ActorID: agent}},
		Proposals: []wire.Proposal{{ID: proposal, ItemID: ptr(item1), ProposerActorID: agent, OnBehalfOfActorID: ptr(human),
			Mutation: wire.ProposedMutation{Name: "setStatus", Version: 1, Args: json.RawMessage(`{"item_id":"` + item1 + `","status_id":"` + status + `"}`)},
			Status:   "open", CreatedAt: at}},
		Initiatives:    []wire.Initiative{{ID: goal, Name: "Launch", Status: "active", LeadActorID: ptr(human), TargetOn: ptr("2027-06-30"), ProjectIDs: []string{project}, Version: 1, CreatedAt: at, UpdatedAt: at}},
		ItemTemplates:  []wire.ItemTemplate{{ID: tmpl, ProjectID: project, Name: "Bug", Title: "Bug:", Priority: 2, StatusID: ptr(status), AssigneeActorID: ptr(agent), LabelIDs: []string{label}, Version: 1, CreatedAt: at, UpdatedAt: at}},
		ProjectUpdates: []wire.ProjectUpdate{{ID: update, ProjectID: project, AuthorActorID: agent, OnBehalfOfActorID: ptr(human), Health: "at_risk", BodyMD: "Slipping", CreatedAt: at}},
		Documents:      []wire.Document{{ID: page, ProjectID: project, Title: "Plan", BodyMD: "Ship it", CreatedByActorID: human, UpdatedByActorID: agent, Version: 2, CreatedAt: at, UpdatedAt: at}},
		Worklogs:       []wire.Worklog{{ID: timelog, ItemID: item1, ActorID: agent, OnBehalfOfActorID: ptr(human), Minutes: 30, SpentOn: "2027-01-04", CreatedAt: at}},
		ProjectLinks:   []wire.ProjectLink{{ID: weblink, ProjectID: project, URL: "https://example.com", Title: "Site", CreatedByActorID: human, CreatedAt: at}},
		Actors:         []export.Actor{{ID: human, Kind: "human", DisplayName: "Kai", Status: "active"}, {ID: agent, Kind: "agent", DisplayName: "Bot", Status: "active"}},
		Events:         &events,
	}
}

func encode(t *testing.T, doc export.Document) []byte {
	t.Helper()
	raw, err := doc.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestDecode(t *testing.T) {
	good := encode(t, fixture())
	set := func(path, value string) []byte {
		var tree map[string]any
		_ = json.Unmarshal(good, &tree)
		var v any
		_ = json.Unmarshal([]byte(value), &v)
		parts := strings.Split(path, "/")
		node := tree
		for _, p := range parts[:len(parts)-1] {
			switch n := node[p].(type) {
			case []any:
				node = n[0].(map[string]any)
			default:
				node = n.(map[string]any)
			}
		}
		if v == nil {
			delete(node, parts[len(parts)-1])
		} else {
			node[parts[len(parts)-1]] = v
		}
		raw, _ := json.Marshal(tree)
		return raw
	}
	tests := []struct {
		name string
		raw  []byte
		want []Problem
	}{
		{"valid", good, nil},
		{"not JSON", []byte("{"), []Problem{{ReasonKey: ReasonInvalid, Detail: "not a JSON object"}}},
		{"other format", set("format", `"acme.export"`), []Problem{{ReasonKey: ReasonFormatUnknown, Pointer: "/format"}}},
		{"newer version", set("format_version", `2`), []Problem{{ReasonKey: ReasonFormatUnknown, Pointer: "/format_version"}}},
		{"missing array", set("labels", `null`), []Problem{{ReasonKey: ReasonInvalid, Pointer: "/labels"}}},
		{"bad item", set("items/title", `7`), []Problem{{ReasonKey: ReasonInvalid, Pointer: "/items/0/title"}}},
		{"bad id", set("projects/id", `"nope"`), []Problem{{ReasonKey: ReasonInvalid, Pointer: "/projects/0/id"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, problems := Decode(tt.raw)
			if !slices.Equal(problems, tt.want) {
				t.Fatalf("problems = %+v, want %+v", problems, tt.want)
			}
			if tt.want == nil && (len(doc.Items) != 2 || doc.Events == nil || len(*doc.Events) != 1) {
				t.Fatalf("doc = %+v", doc)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	tests := []struct {
		name   string
		change func(*export.Document)
		opts   Options
		ex     Existing
		want   []Problem
	}{
		{name: "valid", change: func(*export.Document) {}},
		{name: "actor from the map", change: func(d *export.Document) {
			d.Comments[0].AuthorActorID = other
			d.ProjectUpdates[0].AuthorActorID = other
			d.Documents[0].UpdatedByActorID = other
			d.Worklogs[0].ActorID = other
			d.ItemTemplates[0].AssigneeActorID = ptr(other)
			d.Actors = d.Actors[:1]
			d.Items[0].AssigneeActorID, d.Items[1].AssigneeActorID, d.ItemAccess, d.Proposals = nil, nil, nil, nil
		}, opts: Options{ActorMap: map[string]string{other: other}}, ex: Existing{Actors: map[string]string{other: "agent"}}},
		{name: "project update for a missing project", change: func(d *export.Document) { d.ProjectUpdates[0].ProjectID = other },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/project_updates/0/project_id"}}},
		{name: "project link not https", change: func(d *export.Document) { d.ProjectLinks[0].URL = "ftp://example.com" },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/project_links/0/url", Detail: "not https"}}},
		{name: "worklog on a missing item", change: func(d *export.Document) { d.Worklogs[0].ItemID = other },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/worklogs/0/item_id"}}},
		{name: "worklog of someone else's time", change: func(d *export.Document) { d.Worklogs[0].OnBehalfOfActorID, d.Worklogs[0].SpentByActorID = nil, human },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/worklogs/0/spent_by_actor_id", Detail: "neither the actor nor its principal"}}},
		{name: "worklog on no day", change: func(d *export.Document) { d.Worklogs[0].SpentOn = "soon" },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/worklogs/0/spent_on", Detail: "not a date"}}},
		{name: "document for a missing project", change: func(d *export.Document) { d.Documents[0].ProjectID = other },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/documents/0/project_id"}}},
		{name: "initiative name taken", change: func(*export.Document) {}, ex: Existing{InitiativeNames: map[string]bool{"launch": true}},
			want: []Problem{{ReasonKey: ReasonInitiativeNameTaken, Pointer: "/initiatives/0/name"}}},
		{name: "initiative names repeat", change: func(d *export.Document) {
			d.Initiatives = append(d.Initiatives, wire.Initiative{ID: "0193a5e0-0000-7000-8000-00000000000f", Name: "LAUNCH", Status: "planned", ProjectIDs: []string{}, CreatedAt: d.ExportedAt, UpdatedAt: d.ExportedAt})
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/initiatives/1/name", Detail: "duplicate name"}}},
		{name: "initiative with a missing project", change: func(d *export.Document) { d.Initiatives[0].ProjectIDs = []string{other} },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/initiatives/0/project_ids/0"}}},
		{name: "project icon that is not an emoji", change: func(d *export.Document) { d.Projects[0].Icon = ptr("WEB") },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/projects/0/icon", Detail: "not an emoji"}}},
		{name: "team icon that is not an emoji", change: func(d *export.Document) { d.Teams[0].Icon = ptr("CORE") },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/teams/0/icon", Detail: "not an emoji"}}},
		{name: "project dates out of order", change: func(d *export.Document) {
			d.Projects[0].StartsOn, d.Projects[0].TargetOn = ptr("2027-02-02"), ptr("2027-02-01")
		},
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/projects/0/target_on", Detail: "before starts_on"}}},
		{name: "reply to a missing comment", change: func(d *export.Document) { d.Comments[0].ParentCommentID = ptr(other) },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/comments/0/parent_comment_id"}}},
		{name: "reply to a reply", change: func(d *export.Document) {
			d.Comments = append(d.Comments, d.Comments[0], d.Comments[0])
			d.Comments[1].ID, d.Comments[1].ParentCommentID = "0193a5e0-0000-7000-8000-00000000001e", ptr(comment)
			d.Comments[2].ID, d.Comments[2].ParentCommentID = "0193a5e0-0000-7000-8000-00000000001f", ptr("0193a5e0-0000-7000-8000-00000000001e")
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/comments/2/parent_comment_id", Detail: "not a top-level comment on the same item"}}},
		{name: "resolved without who", change: func(d *export.Document) { d.Comments[0].ResolvedAt = ptr(d.Comments[0].CreatedAt) },
			want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/comments/0/resolved_at", Detail: "resolved_at and resolved_by_actor_id go together"}}},
		{name: "resolved by a missing actor", change: func(d *export.Document) {
			d.Comments[0].ResolvedAt, d.Comments[0].ResolvedByActorID = ptr(d.Comments[0].CreatedAt), ptr(other)
		},
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/comments/0/resolved_by_actor_id"}}},
		{name: "resolved reply", change: func(d *export.Document) {
			d.Comments = append(d.Comments, d.Comments[0])
			d.Comments[1].ID, d.Comments[1].ParentCommentID = "0193a5e0-0000-7000-8000-00000000001e", ptr(comment)
			d.Comments[1].ResolvedAt, d.Comments[1].ResolvedByActorID = ptr(d.Comments[0].CreatedAt), ptr(human)
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/comments/1/resolved_at", Detail: "a reply can't be resolved"}}},
		{name: "label in a missing group", change: func(d *export.Document) { d.Labels[0].ParentLabelID = ptr(other) },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/labels/0/parent_label_id"}}},
		{name: "label group in a group", change: func(d *export.Document) {
			d.Labels = append(d.Labels, d.Labels[0], d.Labels[0])
			d.Labels[1].ID, d.Labels[1].Name, d.Labels[1].ParentLabelID = "0193a5e0-0000-7000-8000-00000000002e", "Type", ptr(label)
			d.Labels[2].ID, d.Labels[2].Name, d.Labels[2].ParentLabelID = "0193a5e0-0000-7000-8000-00000000002f", "Kind", ptr("0193a5e0-0000-7000-8000-00000000002e")
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/labels/2/parent_label_id", Detail: "not a top-level label of the same project"}}},
		{name: "bad reactions", change: func(d *export.Document) {
			d.Comments[0].Reactions = []wire.Reaction{
				{Emoji: "lol", ActorIDs: []string{human}},
				{Emoji: "👍", ActorIDs: []string{human, human}},
				{Emoji: "👍", ActorIDs: []string{other}},
			}
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/comments/0/reactions/0/emoji", Detail: "not an emoji"},
			{ReasonKey: ReasonInvalid, Pointer: "/comments/0/reactions/1/actor_ids/1", Detail: "duplicate actor"},
			{ReasonKey: ReasonInvalid, Pointer: "/comments/0/reactions/2/emoji", Detail: "duplicate emoji"},
			{ReasonKey: ReasonReferenceMissing, Pointer: "/comments/0/reactions/2/actor_ids/0"}}},
		{name: "template for a missing project", change: func(d *export.Document) { d.ItemTemplates[0].ProjectID = other },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/item_templates/0/project_id"},
				{ReasonKey: ReasonInvalid, Pointer: "/item_templates/0/status_id", Detail: "belongs to another project"},
				{ReasonKey: ReasonInvalid, Pointer: "/item_templates/0/label_ids/0", Detail: "belongs to another project"}}},
		{name: "template status missing", change: func(d *export.Document) { d.ItemTemplates[0].StatusID = ptr(other) },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/item_templates/0/status_id"}}},
		{name: "template assignee missing", change: func(d *export.Document) { d.ItemTemplates[0].AssigneeActorID = ptr(other) },
			want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/item_templates/0/assignee_actor_id"}}},
		{name: "ids taken", change: func(*export.Document) {}, ex: Existing{IDs: map[string]bool{item2: true, team: true}},
			want: []Problem{{ReasonKey: ReasonIDConflict, Pointer: "/teams/0/id"}, {ReasonKey: ReasonIDConflict, Pointer: "/items/1/id"}}},
		{name: "ids taken, remapped", change: func(*export.Document) {}, opts: Options{Remap: true}, ex: Existing{IDs: map[string]bool{item2: true}}},
		{name: "keys taken", change: func(*export.Document) {}, ex: Existing{ProjectKeys: map[string]bool{"WEB": true}, TeamKeys: map[string]bool{"CORE": true}},
			want: []Problem{{ReasonKey: ReasonProjectKeyTaken, Pointer: "/projects/0/key"}, {ReasonKey: ReasonTeamKeyTaken, Pointer: "/teams/0/key"}}},
		{name: "duplicates", change: func(d *export.Document) {
			d.Labels = append(d.Labels, wire.Label{ID: status, ProjectID: project})
			d.Items[1].Number = 1
			d.Actors = append(d.Actors, d.Actors[0])
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/labels/1/id", Detail: "duplicate id"},
			{ReasonKey: ReasonInvalid, Pointer: "/actors/2/id", Detail: "duplicate id"},
			{ReasonKey: ReasonInvalid, Pointer: "/items/1/number", Detail: "duplicate number in the project"}}},
		{name: "missing references", change: func(d *export.Document) {
			d.Teams = nil
			d.Items[0].StatusID = label
			d.Items[1].ParentItemID = ptr(comment)
			d.Comments[0].AuthorActorID = other
			d.ItemLinks[0].ToItemID = project
		}, want: []Problem{
			{ReasonKey: ReasonReferenceMissing, Pointer: "/projects/0/team_id"},
			{ReasonKey: ReasonReferenceMissing, Pointer: "/items/0/status_id"},
			{ReasonKey: ReasonReferenceMissing, Pointer: "/items/1/parent_item_id"},
			{ReasonKey: ReasonReferenceMissing, Pointer: "/item_links/0/to_item_id"},
			{ReasonKey: ReasonReferenceMissing, Pointer: "/comments/0/author_actor_id"}}},
		{name: "other project", change: func(d *export.Document) {
			d.Projects = append(d.Projects, wire.Project{ID: "0193a5e0-0000-7000-8000-0000000000c1", Key: "APP"})
			d.Labels[0].ProjectID = "0193a5e0-0000-7000-8000-0000000000c1"
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/items/0/label_ids/0", Detail: "belongs to another project"},
			{ReasonKey: ReasonInvalid, Pointer: "/items/1/label_ids/0", Detail: "belongs to another project"},
			{ReasonKey: ReasonInvalid, Pointer: "/item_templates/0/label_ids/0", Detail: "belongs to another project"}}},
		{name: "parent in another project", change: func(d *export.Document) {
			d.Projects = append(d.Projects, wire.Project{ID: "0193a5e0-0000-7000-8000-0000000000c1", Key: "APP"})
			d.Items[0].ProjectID = "0193a5e0-0000-7000-8000-0000000000c1"
			d.Items[0].LabelIDs, d.Items[0].StatusID, d.Items[0].CycleID, d.Items[0].ReleaseID = nil, status, nil, nil
		}, want: []Problem{{ReasonKey: ReasonInvalid, Pointer: "/items/0/status_id", Detail: "belongs to another project"},
			{ReasonKey: ReasonInvalid, Pointer: "/items/1/parent_item_id", Detail: "belongs to another project"}}},
		{name: "proposed createItem", change: func(d *export.Document) {
			d.Proposals[0].ItemID = nil
			d.Proposals[0].Mutation = wire.ProposedMutation{Name: "createItem", Version: 1, Args: json.RawMessage(`{"project_id":"` + project + `"}`)}
		}},
		{name: "proposed createItem elsewhere", change: func(d *export.Document) {
			d.Proposals[0].ItemID = nil
			d.Proposals[0].Mutation = wire.ProposedMutation{Name: "createItem", Version: 1, Args: json.RawMessage(`{"project_id":"` + other + `"}`)}
		}, want: []Problem{{ReasonKey: ReasonReferenceMissing, Pointer: "/proposals/0/mutation/args/project_id"}}},
		{name: "bad actor map", change: func(*export.Document) {},
			opts: Options{ActorMap: map[string]string{human: other, agent: "0193a5e0-0000-7000-8000-0000000000b2"}},
			ex:   Existing{Actors: map[string]string{other: "agent"}},
			want: []Problem{{ReasonKey: ReasonActorMapInvalid, Pointer: "/" + human, Detail: "maps a human to a agent"},
				{ReasonKey: ReasonActorMapInvalid, Pointer: "/" + agent, Detail: "no such actor in the workspace"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := fixture()
			tt.change(&doc)
			got := Check(doc, tt.opts, tt.ex)
			slices.SortStableFunc(got, func(a, b Problem) int { return strings.Compare(order(a), order(b)) })
			want := slices.Clone(tt.want)
			slices.SortStableFunc(want, func(a, b Problem) int { return strings.Compare(order(a), order(b)) })
			if !slices.Equal(got, want) {
				t.Fatalf("problems =\n%+v\nwant\n%+v", got, want)
			}
		})
	}
}

func order(p Problem) string { return p.Pointer + p.ReasonKey }

func TestCheck_CapsProblems(t *testing.T) {
	doc := fixture()
	for i := range MaxProblems + 5 {
		doc.ItemLinks = append(doc.ItemLinks, wire.ItemLink{FromItemID: item1, ToItemID: fmt.Sprintf("0193a5e0-0000-7000-8000-%012d", i+100)})
	}
	if got := Check(doc, Options{}, Existing{}); len(got) != MaxProblems {
		t.Fatalf("%d problems", len(got))
	}
}

func TestLookups(t *testing.T) {
	l := Options{ActorMap: map[string]string{agent: other}}.Lookups(fixture())
	if len(l.EntityIDs) != 17 || !slices.Equal(l.ProjectKeys, []string{"WEB"}) || !slices.Equal(l.TeamKeys, []string{"CORE"}) ||
		!slices.Equal(l.ActorIDs, []string{human, agent, other}) {
		t.Fatalf("lookups = %+v", l)
	}
}

func TestPlanActors(t *testing.T) {
	doc := fixture()
	doc.Actors = append(doc.Actors, export.Actor{ID: other, Kind: "human", DisplayName: "Ana", Status: "disabled"},
		export.Actor{ID: "0193a5e0-0000-7000-8000-0000000000a3", Kind: "app", DisplayName: "Sync", Status: "active"})
	ex := Existing{Actors: map[string]string{other: "human", "0193a5e0-0000-7000-8000-0000000000a3": "agent", "0193a5e0-0000-7000-8000-0000000000b9": "agent"}}
	opts := Options{ActorMap: map[string]string{agent: "0193a5e0-0000-7000-8000-0000000000b9"}}
	plan := PlanActors(doc, opts, ex, func() string { return "0193a5e0-0000-7000-8000-0000000000d1" })
	want := map[string]string{
		human:                                  human,                                  // free: kept
		agent:                                  "0193a5e0-0000-7000-8000-0000000000b9", // mapped
		other:                                  other,                                  // the same actor
		"0193a5e0-0000-7000-8000-0000000000a3": "0193a5e0-0000-7000-8000-0000000000d1", // taken by another kind
	}
	if fmt.Sprint(plan.Map) != fmt.Sprint(want) {
		t.Fatalf("map = %v", plan.Map)
	}
	if fmt.Sprint(plan.Create) != fmt.Sprint([]NewActor{{human, "Kai"}, {"0193a5e0-0000-7000-8000-0000000000d1", "Sync"}}) {
		t.Fatalf("create = %v", plan.Create)
	}
}

func TestRemap(t *testing.T) {
	n := 0
	out, err := Remap(fixture(), func() string {
		n++
		return fmt.Sprintf("0193a5e0-0000-7000-9000-%012d", n)
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(encode(t, out))
	for _, old := range []string{team, project, status, label, cycle, release, item1, item2, comment, attach, proposal} {
		if strings.Contains(raw, old) {
			t.Fatalf("%s survived: %s", old, raw)
		}
	}
	if !strings.Contains(raw, human) || !strings.Contains(raw, agent) {
		t.Fatal("actor ids were remapped")
	}
	it := out.Items[1]
	if it.ProjectID != out.Projects[0].ID || *it.ParentItemID != out.Items[0].ID || it.StatusID != out.Statuses[0].ID || it.LabelIDs[0] != out.Labels[0].ID {
		t.Fatalf("item = %+v", it)
	}
	if !strings.Contains(string(out.Proposals[0].Mutation.Args), out.Items[0].ID) || (*out.Events)[0].Subject.ID != out.Items[0].ID {
		t.Fatalf("args and events not remapped: %s", raw)
	}
	if problems := Check(out, Options{}, Existing{}); problems != nil {
		t.Fatalf("remapped document has problems: %+v", problems)
	}
}

func TestMapActors(t *testing.T) {
	plan := ActorPlan{Map: map[string]string{human: other, agent: agent}}
	out, err := MapActors(fixture(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if out.Items[0].CreatedByActorID != other || *out.Comments[0].OnBehalfOfActorID != other || out.Teams[0].MemberActorIDs[0] != other ||
		(*out.Events)[0].Actor.ID != other || out.Actors[0].ID != human {
		t.Fatalf("doc = %+v", out)
	}
}

func TestParentsFirst(t *testing.T) {
	a, b, c := wire.Item{ID: "a", ParentItemID: ptr("b")}, wire.Item{ID: "b", ParentItemID: ptr("c")}, wire.Item{ID: "c"}
	var ids []string
	for _, it := range parentsFirst([]wire.Item{a, b, c, {ID: "d", ParentItemID: ptr("elsewhere")}}) {
		ids = append(ids, it.ID)
	}
	if !slices.Equal(ids, []string{"c", "b", "a", "d"}) {
		t.Fatalf("order = %v", ids)
	}
}
