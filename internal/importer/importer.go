// Package importer checks and prepares export documents for import into a
// workspace (specs/export.md, Importing). It reads nothing itself: the
// caller looks up what the document needs to know about the workspace and
// passes it in as Existing.
package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/export"
	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/wire"
)

// MaxProblems is the most problems a job reports (ImportJob.problems).
const MaxProblems = 1000

// Reasons (specs/export.md, Import reasons).
const (
	ReasonFormatUnknown       = "import.format_unknown"
	ReasonInvalid             = "import.invalid"
	ReasonReferenceMissing    = "import.reference_missing"
	ReasonIDConflict          = "import.id_conflict"
	ReasonProjectKeyTaken     = "import.project_key_taken"
	ReasonTeamKeyTaken        = "import.team_key_taken"
	ReasonInitiativeNameTaken = "import.initiative_name_taken"
	ReasonActorMapInvalid     = "import.actor_map_invalid"
	ReasonTooLarge            = "import.too_large"
)

// Problem is one ImportProblem: what is wrong, and where in the document.
type Problem struct {
	ReasonKey string `json:"reason_key"`
	Pointer   string `json:"pointer"`
	Detail    string `json:"detail,omitempty"`
}

// Decode reads a document. It checks the format first, so a document from
// an unknown format version gets import.format_unknown rather than a list
// of schema problems, and then the ExportDocument schema.
func Decode(raw []byte) (export.Document, []Problem) {
	var head struct {
		Format        any `json:"format"`
		FormatVersion any `json:"format_version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return export.Document{}, []Problem{{ReasonKey: ReasonInvalid, Pointer: "", Detail: "not a JSON object"}}
	}
	if head.Format != export.Format {
		return export.Document{}, []Problem{{ReasonKey: ReasonFormatUnknown, Pointer: "/format"}}
	}
	if v, ok := head.FormatVersion.(float64); !ok || v != export.FormatVersion {
		return export.Document{}, []Problem{{ReasonKey: ReasonFormatUnknown, Pointer: "/format_version"}}
	}
	cat, err := spec.Mutations()
	if err != nil {
		return export.Document{}, []Problem{{ReasonKey: ReasonInvalid, Detail: err.Error()}}
	}
	if err := cat.ValidateExportDocument(raw); err != nil {
		var aerr *spec.ArgsError
		if errors.As(err, &aerr) {
			return export.Document{}, []Problem{{ReasonKey: ReasonInvalid, Pointer: aerr.Field}}
		}
		return export.Document{}, []Problem{{ReasonKey: ReasonInvalid, Detail: err.Error()}}
	}
	var doc export.Document
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		return export.Document{}, []Problem{{ReasonKey: ReasonInvalid, Detail: err.Error()}}
	}
	return doc, nil
}

// Options are the caller's import options.
type Options struct {
	// Remap gives every imported entity a new id (id_conflict=remap).
	Remap bool
	// ActorMap maps source actor ids to actors of the workspace.
	ActorMap map[string]string
}

// Existing is what the workspace already holds, as far as the document
// asks (see Lookups).
type Existing struct {
	// IDs are the document's entity ids that are already taken.
	IDs map[string]bool
	// ProjectKeys and TeamKeys are the document's keys already in use.
	ProjectKeys map[string]bool
	TeamKeys    map[string]bool
	// InitiativeNames are the document's initiative names already in use,
	// lower-cased.
	InitiativeNames map[string]bool
	// Actors are the workspace actors among the actor map's targets and
	// the document's actor ids, by id, with their kind.
	Actors map[string]string
}

// Lookups lists what Check needs to know about the workspace.
type Lookups struct {
	EntityIDs       []string // every entity id in the document
	ProjectKeys     []string
	TeamKeys        []string
	InitiativeNames []string // lower-cased
	ActorIDs        []string // the document's actors and the actor map's targets
}

// Lookups returns what to look up in the workspace for Check.
func (o Options) Lookups(doc export.Document) Lookups {
	var l Lookups
	for _, e := range entities(doc) {
		l.EntityIDs = append(l.EntityIDs, e.id)
	}
	for _, p := range doc.Projects {
		l.ProjectKeys = append(l.ProjectKeys, p.Key)
	}
	for _, t := range doc.Teams {
		l.TeamKeys = append(l.TeamKeys, t.Key)
	}
	for _, in := range doc.Initiatives {
		l.InitiativeNames = append(l.InitiativeNames, strings.ToLower(in.Name))
	}
	for _, a := range doc.Actors {
		l.ActorIDs = append(l.ActorIDs, a.ID)
	}
	for _, target := range o.ActorMap {
		l.ActorIDs = append(l.ActorIDs, target)
	}
	slices.Sort(l.ActorIDs)
	l.ActorIDs = slices.Compact(l.ActorIDs)
	return l
}

type entity struct {
	kind, id, pointer string
}

// entities lists every entity with an id of its own, in document order.
func entities(doc export.Document) []entity {
	var out []entity
	add := func(kind string, n int, id func(int) string) {
		for i := range n {
			out = append(out, entity{kind, id(i), "/" + kind + "/" + strconv.Itoa(i) + "/id"})
		}
	}
	add("projects", len(doc.Projects), func(i int) string { return doc.Projects[i].ID })
	add("statuses", len(doc.Statuses), func(i int) string { return doc.Statuses[i].ID })
	add("labels", len(doc.Labels), func(i int) string { return doc.Labels[i].ID })
	add("cycles", len(doc.Cycles), func(i int) string { return doc.Cycles[i].ID })
	add("releases", len(doc.Releases), func(i int) string { return doc.Releases[i].ID })
	add("teams", len(doc.Teams), func(i int) string { return doc.Teams[i].ID })
	add("items", len(doc.Items), func(i int) string { return doc.Items[i].ID })
	add("comments", len(doc.Comments), func(i int) string { return doc.Comments[i].ID })
	add("attachments", len(doc.Attachments), func(i int) string { return doc.Attachments[i].ID })
	add("proposals", len(doc.Proposals), func(i int) string { return doc.Proposals[i].ID })
	add("project_updates", len(doc.ProjectUpdates), func(i int) string { return doc.ProjectUpdates[i].ID })
	add("item_templates", len(doc.ItemTemplates), func(i int) string { return doc.ItemTemplates[i].ID })
	add("initiatives", len(doc.Initiatives), func(i int) string { return doc.Initiatives[i].ID })
	add("documents", len(doc.Documents), func(i int) string { return doc.Documents[i].ID })
	add("worklogs", len(doc.Worklogs), func(i int) string { return doc.Worklogs[i].ID })
	add("project_links", len(doc.ProjectLinks), func(i int) string { return doc.ProjectLinks[i].ID })
	return out
}

type checker struct {
	problems []Problem
}

func (c *checker) add(reason, pointer, detail string) {
	if len(c.problems) < MaxProblems {
		c.problems = append(c.problems, Problem{ReasonKey: reason, Pointer: pointer, Detail: detail})
	}
}

// Check finds everything that stops the document from being imported:
// duplicate ids or keys inside it, references that resolve neither inside
// it nor through the actor map, ids and keys the workspace already uses,
// and an invalid actor map. Nothing may be written when it reports a
// problem.
func Check(doc export.Document, opts Options, ex Existing) []Problem {
	c := &checker{}
	ids := map[string]string{} // entity id -> its kind
	for _, e := range entities(doc) {
		if _, dup := ids[e.id]; dup {
			c.add(ReasonInvalid, e.pointer, "duplicate id")
			continue
		}
		ids[e.id] = e.kind
		if !opts.Remap && ex.IDs[e.id] {
			c.add(ReasonIDConflict, e.pointer, "")
		}
	}
	keys := map[string]bool{}
	for i, p := range doc.Projects {
		ptr := "/projects/" + strconv.Itoa(i) + "/key"
		switch {
		case keys[p.Key]:
			c.add(ReasonInvalid, ptr, "duplicate key")
		case ex.ProjectKeys[p.Key]:
			c.add(ReasonProjectKeyTaken, ptr, "")
		}
		keys[p.Key] = true
	}
	teamKeys := map[string]bool{}
	for i, t := range doc.Teams {
		ptr := "/teams/" + strconv.Itoa(i) + "/key"
		switch {
		case teamKeys[t.Key]:
			c.add(ReasonInvalid, ptr, "duplicate key")
		case ex.TeamKeys[t.Key]:
			c.add(ReasonTeamKeyTaken, ptr, "")
		}
		teamKeys[t.Key] = true
	}
	initiativeNames := map[string]bool{}
	for i, in := range doc.Initiatives {
		ptr := "/initiatives/" + strconv.Itoa(i) + "/name"
		name := strings.ToLower(in.Name)
		switch {
		case initiativeNames[name]:
			c.add(ReasonInvalid, ptr, "duplicate name")
		case ex.InitiativeNames[name]:
			c.add(ReasonInitiativeNameTaken, ptr, "")
		}
		initiativeNames[name] = true
	}

	actors := map[string]string{} // source actor id -> kind
	for i, a := range doc.Actors {
		if _, dup := actors[a.ID]; dup {
			c.add(ReasonInvalid, "/actors/"+strconv.Itoa(i)+"/id", "duplicate id")
		}
		actors[a.ID] = a.Kind
	}
	for _, src := range sortedKeys(opts.ActorMap) {
		target := opts.ActorMap[src]
		ptr := "/" + escape(src)
		kind, known := ex.Actors[target]
		switch srcKind, inDoc := actors[src]; {
		case !known:
			c.add(ReasonActorMapInvalid, ptr, "no such actor in the workspace")
		case inDoc && srcKind != kind:
			c.add(ReasonActorMapInvalid, ptr, "maps a "+srcKind+" to a "+kind)
		}
	}

	r := refs{c: c, ids: ids, actors: actors, actorMap: opts.ActorMap}
	projectOf := map[string]string{}
	for i, s := range doc.Statuses {
		r.entity(ptrf("statuses", i, "project_id"), s.ProjectID, "projects")
		projectOf[s.ID] = s.ProjectID
	}
	labelParent := map[string]*string{}
	for i, l := range doc.Labels {
		r.entity(ptrf("labels", i, "project_id"), l.ProjectID, "projects")
		projectOf[l.ID] = l.ProjectID
		labelParent[l.ID] = l.ParentLabelID
	}
	for i, l := range doc.Labels {
		if l.ParentLabelID == nil {
			continue
		}
		at := ptrf("labels", i, "parent_label_id")
		r.entity(at, *l.ParentLabelID, "labels")
		if parent, ok := labelParent[*l.ParentLabelID]; ok && (parent != nil || projectOf[*l.ParentLabelID] != l.ProjectID || *l.ParentLabelID == l.ID) {
			c.add(ReasonInvalid, at, "not a top-level label of the same project")
		}
	}
	for i, cy := range doc.Cycles {
		r.entity(ptrf("cycles", i, "project_id"), cy.ProjectID, "projects")
		projectOf[cy.ID] = cy.ProjectID
	}
	for i, rel := range doc.Releases {
		r.entity(ptrf("releases", i, "project_id"), rel.ProjectID, "projects")
		projectOf[rel.ID] = rel.ProjectID
	}
	for i, p := range doc.Projects {
		r.optEntity(ptrf("projects", i, "team_id"), p.TeamID, "teams")
		r.optActor(ptrf("projects", i, "lead_actor_id"), p.LeadActorID)
		if p.Icon != nil && !domain.IsReactionEmoji(*p.Icon) {
			c.add(ReasonInvalid, ptrf("projects", i, "icon"), "not an emoji")
		}
		if p.StartsOn != nil && p.TargetOn != nil && *p.TargetOn < *p.StartsOn {
			c.add(ReasonInvalid, ptrf("projects", i, "target_on"), "before starts_on")
		}
	}
	for i, t := range doc.Teams {
		if t.Icon != nil && !domain.IsReactionEmoji(*t.Icon) {
			c.add(ReasonInvalid, ptrf("teams", i, "icon"), "not an emoji")
		}
		for j, a := range t.MemberActorIDs {
			r.actor(ptrf("teams", i, "member_actor_ids")+"/"+strconv.Itoa(j), a)
		}
	}
	for _, it := range doc.Items {
		projectOf[it.ID] = it.ProjectID
	}
	numbers := map[string]bool{}
	for i, it := range doc.Items {
		r.entity(ptrf("items", i, "project_id"), it.ProjectID, "projects")
		number := it.ProjectID + "#" + strconv.Itoa(it.Number)
		if numbers[number] {
			c.add(ReasonInvalid, ptrf("items", i, "number"), "duplicate number in the project")
		}
		numbers[number] = true
		samePlace := func(field string, id *string) {
			if id == nil {
				return
			}
			if p, ok := projectOf[*id]; ok && p != it.ProjectID {
				c.add(ReasonInvalid, ptrf("items", i, field), "belongs to another project")
			}
		}
		r.entity(ptrf("items", i, "status_id"), it.StatusID, "statuses")
		samePlace("status_id", &it.StatusID)
		r.optEntity(ptrf("items", i, "cycle_id"), it.CycleID, "cycles")
		samePlace("cycle_id", it.CycleID)
		r.optEntity(ptrf("items", i, "release_id"), it.ReleaseID, "releases")
		samePlace("release_id", it.ReleaseID)
		r.optEntity(ptrf("items", i, "parent_item_id"), it.ParentItemID, "items")
		samePlace("parent_item_id", it.ParentItemID)
		for j, l := range it.LabelIDs {
			r.entity(ptrf("items", i, "label_ids")+"/"+strconv.Itoa(j), l, "labels")
			samePlace("label_ids/"+strconv.Itoa(j), &l)
		}
		r.optActor(ptrf("items", i, "assignee_actor_id"), it.AssigneeActorID)
		r.actor(ptrf("items", i, "created_by_actor_id"), it.CreatedByActorID)
	}
	for i, l := range doc.ItemLinks {
		r.entity(ptrf("item_links", i, "from_item_id"), l.FromItemID, "items")
		r.entity(ptrf("item_links", i, "to_item_id"), l.ToItemID, "items")
	}
	for i, u := range doc.ProjectUpdates {
		r.entity(ptrf("project_updates", i, "project_id"), u.ProjectID, "projects")
		r.actor(ptrf("project_updates", i, "author_actor_id"), u.AuthorActorID)
		r.optActor(ptrf("project_updates", i, "on_behalf_of_actor_id"), u.OnBehalfOfActorID)
	}
	for i, d := range doc.Documents {
		r.entity(ptrf("documents", i, "project_id"), d.ProjectID, "projects")
		r.actor(ptrf("documents", i, "created_by_actor_id"), d.CreatedByActorID)
		r.actor(ptrf("documents", i, "updated_by_actor_id"), d.UpdatedByActorID)
	}
	for i, t := range doc.ItemTemplates {
		r.entity(ptrf("item_templates", i, "project_id"), t.ProjectID, "projects")
		r.optActor(ptrf("item_templates", i, "assignee_actor_id"), t.AssigneeActorID)
		if t.StatusID != nil {
			r.entity(ptrf("item_templates", i, "status_id"), *t.StatusID, "statuses")
			if p, ok := projectOf[*t.StatusID]; ok && p != t.ProjectID {
				c.add(ReasonInvalid, ptrf("item_templates", i, "status_id"), "belongs to another project")
			}
		}
		for j, l := range t.LabelIDs {
			r.entity(ptrf("item_templates", i, "label_ids")+"/"+strconv.Itoa(j), l, "labels")
			if p, ok := projectOf[l]; ok && p != t.ProjectID {
				c.add(ReasonInvalid, ptrf("item_templates", i, "label_ids")+"/"+strconv.Itoa(j), "belongs to another project")
			}
		}
	}
	for i, in := range doc.Initiatives {
		r.optActor(ptrf("initiatives", i, "lead_actor_id"), in.LeadActorID)
		for j, p := range in.ProjectIDs {
			r.entity(ptrf("initiatives", i, "project_ids")+"/"+strconv.Itoa(j), p, "projects")
		}
	}
	comments := map[string]wire.Comment{}
	for _, cm := range doc.Comments {
		comments[cm.ID] = cm
	}
	for i, cm := range doc.Comments {
		r.entity(ptrf("comments", i, "item_id"), cm.ItemID, "items")
		if cm.ParentCommentID != nil {
			r.entity(ptrf("comments", i, "parent_comment_id"), *cm.ParentCommentID, "comments")
			if p, ok := comments[*cm.ParentCommentID]; ok && (p.ItemID != cm.ItemID || p.ParentCommentID != nil) {
				c.add(ReasonInvalid, ptrf("comments", i, "parent_comment_id"), "not a top-level comment on the same item")
			}
		}
		r.actor(ptrf("comments", i, "author_actor_id"), cm.AuthorActorID)
		r.optActor(ptrf("comments", i, "on_behalf_of_actor_id"), cm.OnBehalfOfActorID)
		r.optActor(ptrf("comments", i, "resolved_by_actor_id"), cm.ResolvedByActorID)
		switch {
		case (cm.ResolvedAt == nil) != (cm.ResolvedByActorID == nil):
			c.add(ReasonInvalid, ptrf("comments", i, "resolved_at"), "resolved_at and resolved_by_actor_id go together")
		case cm.ResolvedAt != nil && cm.ParentCommentID != nil:
			c.add(ReasonInvalid, ptrf("comments", i, "resolved_at"), "a reply can't be resolved")
		}
		emoji := map[string]bool{}
		for j, re := range cm.Reactions {
			at := ptrf("comments", i, "reactions") + fmt.Sprintf("/%d", j)
			if !domain.IsReactionEmoji(re.Emoji) {
				c.add(ReasonInvalid, at+"/emoji", "not an emoji")
			} else if emoji[re.Emoji] {
				c.add(ReasonInvalid, at+"/emoji", "duplicate emoji")
			}
			emoji[re.Emoji] = true
			seen := map[string]bool{}
			for k, a := range re.ActorIDs {
				if seen[a] {
					c.add(ReasonInvalid, fmt.Sprintf("%s/actor_ids/%d", at, k), "duplicate actor")
				}
				seen[a] = true
				r.actor(fmt.Sprintf("%s/actor_ids/%d", at, k), a)
			}
		}
	}
	for i, l := range doc.ProjectLinks {
		r.entity(ptrf("project_links", i, "project_id"), l.ProjectID, "projects")
		r.actor(ptrf("project_links", i, "created_by_actor_id"), l.CreatedByActorID)
		if !strings.HasPrefix(l.URL, "https://") {
			c.add(ReasonInvalid, ptrf("project_links", i, "url"), "not https")
		}
	}
	for i, wl := range doc.Worklogs {
		r.entity(ptrf("worklogs", i, "item_id"), wl.ItemID, "items")
		r.actor(ptrf("worklogs", i, "actor_id"), wl.ActorID)
		r.optActor(ptrf("worklogs", i, "on_behalf_of_actor_id"), wl.OnBehalfOfActorID)
		if wl.SpentByActorID != "" {
			r.actor(ptrf("worklogs", i, "spent_by_actor_id"), wl.SpentByActorID)
			if wl.SpentByActorID != wl.ActorID && (wl.OnBehalfOfActorID == nil || wl.SpentByActorID != *wl.OnBehalfOfActorID) {
				c.add(ReasonInvalid, ptrf("worklogs", i, "spent_by_actor_id"), "neither the actor nor its principal")
			}
		}
		if _, err := time.Parse(time.DateOnly, wl.SpentOn); err != nil {
			c.add(ReasonInvalid, ptrf("worklogs", i, "spent_on"), "not a date")
		}
	}
	for i, a := range doc.Attachments {
		r.entity(ptrf("attachments", i, "item_id"), a.ItemID, "items")
		r.optActor(ptrf("attachments", i, "source_app_actor_id"), a.SourceAppActorID)
		r.actor(ptrf("attachments", i, "created_by_actor_id"), a.CreatedByActorID)
	}
	for i, m := range doc.ProjectMembers {
		r.entity(ptrf("project_members", i, "project_id"), m.ProjectID, "projects")
		r.actor(ptrf("project_members", i, "actor_id"), m.ActorID)
	}
	for i, g := range doc.ItemAccess {
		r.entity(ptrf("item_access", i, "item_id"), g.ItemID, "items")
		r.actor(ptrf("item_access", i, "actor_id"), g.ActorID)
	}
	for i, p := range doc.Proposals {
		r.optEntity(ptrf("proposals", i, "item_id"), p.ItemID, "items")
		if p.ItemID == nil {
			// A proposed createItem names its project in its args.
			var args struct {
				ProjectID string `json:"project_id"`
			}
			_ = json.Unmarshal(p.Mutation.Args, &args)
			r.entity(ptrf("proposals", i, "mutation")+"/args/project_id", args.ProjectID, "projects")
		}
		r.actor(ptrf("proposals", i, "proposer_actor_id"), p.ProposerActorID)
		r.optActor(ptrf("proposals", i, "on_behalf_of_actor_id"), p.OnBehalfOfActorID)
		r.optActor(ptrf("proposals", i, "reviewed_by_actor_id"), p.ReviewedByActorID)
	}
	return c.problems
}

type refs struct {
	c        *checker
	ids      map[string]string
	actors   map[string]string
	actorMap map[string]string
}

func (r refs) entity(ptr, id, kind string) {
	if got := r.ids[id]; got != kind {
		r.c.add(ReasonReferenceMissing, ptr, "")
	}
}

func (r refs) optEntity(ptr string, id *string, kind string) {
	if id != nil {
		r.entity(ptr, *id, kind)
	}
}

func (r refs) actor(ptr, id string) {
	if _, ok := r.actors[id]; ok {
		return
	}
	if _, ok := r.actorMap[id]; ok {
		return
	}
	r.c.add(ReasonReferenceMissing, ptr, "")
}

func (r refs) optActor(ptr string, id *string) {
	if id != nil {
		r.actor(ptr, *id)
	}
}

func ptrf(kind string, i int, field string) string {
	return "/" + kind + "/" + strconv.Itoa(i) + "/" + field
}

// escape escapes a JSON pointer token (RFC 6901).
func escape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '~':
			b.WriteString("~0")
		case '/':
			b.WriteString("~1")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// ActorPlan says what each source actor becomes in the workspace.
type ActorPlan struct {
	// Map maps every source actor id to a workspace actor id.
	Map map[string]string
	// Create lists the disabled human actors to create, with their
	// workspace ids and the source display names.
	Create []NewActor
}

// NewActor is a disabled human actor that keeps imported history readable.
type NewActor struct {
	ID          string
	DisplayName string
}

// PlanActors decides what each source actor becomes (specs/export.md,
// Importing, step 2). A source actor in the actor map becomes its target.
// One whose id is already a workspace actor of the same kind is that
// actor. Any other becomes a new disabled human with the source display
// name, keeping its id when the id is free. Call it only after Check found
// no problems.
func PlanActors(doc export.Document, opts Options, ex Existing, newID func() string) ActorPlan {
	p := ActorPlan{Map: map[string]string{}}
	for _, a := range doc.Actors {
		if target, ok := opts.ActorMap[a.ID]; ok {
			p.Map[a.ID] = target
			continue
		}
		kind, taken := ex.Actors[a.ID]
		if taken && kind == a.Kind {
			p.Map[a.ID] = a.ID
			continue
		}
		id := a.ID
		if taken {
			id = newID()
		}
		p.Map[a.ID] = id
		p.Create = append(p.Create, NewActor{ID: id, DisplayName: a.DisplayName})
	}
	for src, target := range opts.ActorMap {
		if _, ok := p.Map[src]; !ok {
			p.Map[src] = target
		}
	}
	return p
}

// Remap gives every entity of the document a new id from newID and
// rewrites every reference to it, wherever it appears: in fields, in
// proposals' mutation args and evidence, in custom field values and in
// events. Actor ids are left alone; MapActors handles them.
func Remap(doc export.Document, newID func() string) (export.Document, error) {
	m := map[string]string{}
	for _, e := range entities(doc) {
		if _, ok := m[e.id]; !ok {
			m[e.id] = newID()
		}
	}
	return replaceStrings(doc, m)
}

// MapActors rewrites every source actor id in the document, apart from the
// actor list itself, to its workspace actor from the plan.
func MapActors(doc export.Document, plan ActorPlan) (export.Document, error) {
	actors := doc.Actors
	doc.Actors = nil
	out, err := replaceStrings(doc, plan.Map)
	out.Actors = actors
	return out, err
}

// replaceStrings replaces every JSON string in the document that is a key
// of m with its value. Ids are UUIDs, so no other string matches one.
func replaceStrings(doc export.Document, m map[string]string) (export.Document, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return export.Document{}, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return export.Document{}, err
	}
	tree = replaceIn(tree, m)
	if raw, err = json.Marshal(tree); err != nil {
		return export.Document{}, err
	}
	var out export.Document
	if err := json.Unmarshal(raw, &out); err != nil {
		return export.Document{}, fmt.Errorf("importer: remapped document: %w", err)
	}
	return out, nil
}

func replaceIn(v any, m map[string]string) any {
	switch t := v.(type) {
	case string:
		if r, ok := m[t]; ok {
			return r
		}
		return t
	case []any:
		for i := range t {
			t[i] = replaceIn(t[i], m)
		}
		return t
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			// Custom field values are keyed by field id.
			if r, ok := m[k]; ok {
				k = r
			}
			out[k] = replaceIn(val, m)
		}
		return out
	default:
		return v
	}
}
