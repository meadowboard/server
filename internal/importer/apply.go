package importer

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/export"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// MaxDocumentBytes is the largest document an import accepts, before
// compression (specs/export.md).
const MaxDocumentBytes = 1 << 30

// Runner works through the import jobs of one workspace database.
type Runner struct {
	DB    *store.DB
	NewID func() string
	Now   func() time.Time
}

// Process takes a claimed job as far as it goes: it validates the
// document and, unless the job is a dry run or the document has problems,
// writes it. A job that fails part-way through is continued by the next
// claim, which skips the projects already written.
func (r *Runner) Process(ctx context.Context, job store.ImportJob) error {
	switch job.Status {
	case "validating":
		return r.validate(ctx, job)
	case "applying":
		doc, err := r.readDocument(ctx, job.ID)
		if err != nil {
			return err
		}
		return r.apply(ctx, job, doc)
	}
	return nil
}

// Fail ends a job that could not be processed.
func (r *Runner) Fail(ctx context.Context, job store.ImportJob) error {
	return r.DB.FinishImport(ctx, job.ID, "failed", job.Counts, nil, r.Now())
}

func (r *Runner) fail(ctx context.Context, job store.ImportJob, problems []Problem) error {
	raw, err := json.Marshal(problems)
	if err != nil {
		return err
	}
	return r.DB.FinishImport(ctx, job.ID, "failed", nil, raw, r.Now())
}

var errTooLarge = errors.New("importer: document too large")

func (r *Runner) readDocument(ctx context.Context, id string) ([]byte, error) {
	gz, err := r.DB.ImportDocument(ctx, id)
	if err != nil {
		return nil, err
	}
	return gunzip(gz)
}

func gunzip(gz []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(zr, MaxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxDocumentBytes {
		return nil, errTooLarge
	}
	return raw, nil
}

// Counts returns what an import writes, by kind.
func Counts(doc export.Document, plan ActorPlan) map[string]int {
	c := doc.Counts()
	c["actors"] = len(plan.Create)
	return c
}

func (r *Runner) validate(ctx context.Context, job store.ImportJob) error {
	raw, err := r.readDocument(ctx, job.ID)
	if errors.Is(err, errTooLarge) {
		return r.fail(ctx, job, []Problem{{ReasonKey: ReasonTooLarge}})
	}
	if err != nil {
		return err
	}
	doc, problems := Decode(raw)
	if problems != nil {
		return r.fail(ctx, job, problems)
	}
	opts := Options{Remap: job.Remap, ActorMap: job.ActorMap}
	l := opts.Lookups(doc)
	found, err := r.DB.LookUpImport(ctx, l.EntityIDs, l.ProjectKeys, l.TeamKeys, l.InitiativeNames, l.ActorIDs)
	if err != nil {
		return err
	}
	ex := Existing{IDs: found.IDs, ProjectKeys: found.ProjectKeys, TeamKeys: found.TeamKeys, InitiativeNames: found.InitiativeNames, Actors: found.Actors}
	if problems := Check(doc, opts, ex); problems != nil {
		return r.fail(ctx, job, problems)
	}
	plan := PlanActors(doc, opts, ex, r.NewID)
	counts := Counts(doc, plan)
	if job.DryRun {
		return r.DB.FinishImport(ctx, job.ID, "done", counts, nil, r.Now())
	}
	if opts.Remap {
		if doc, err = Remap(doc, r.NewID); err != nil {
			return err
		}
	}
	if doc, err = MapActors(doc, plan); err != nil {
		return err
	}
	encoded, err := doc.Encode()
	if err != nil {
		return err
	}
	prepared, err := export.Gzip(encoded)
	if err != nil {
		return err
	}
	now := r.Now()
	err = r.DB.InTx(ctx, func(tx *store.Tx) error {
		w := writer{tx: tx, job: job, newID: r.NewID, now: now}
		for _, a := range plan.Create {
			if err := tx.ImportActor(ctx, a.ID, a.DisplayName, now); err != nil {
				return err
			}
			if err := w.event(ctx, "actor.created", store.Subject{Kind: "actor", ID: a.ID},
				map[string]any{"actor": wire.Actor{ID: a.ID, Kind: "human", DisplayName: a.DisplayName}}); err != nil {
				return err
			}
		}
		for _, t := range doc.Teams {
			if err := tx.ImportTeam(ctx, toTeam(t), job.ActorID, now); err != nil {
				return err
			}
			if err := w.event(ctx, "team.created", store.Subject{Kind: "team", ID: t.ID}, map[string]any{"team": t}); err != nil {
				return err
			}
		}
		return tx.StartApplyingImport(ctx, job.ID, prepared, counts)
	})
	if err != nil {
		return err
	}
	job.Status, job.Counts = "applying", counts
	return r.apply(ctx, job, encoded)
}

// apply writes a prepared document, one transaction per project, and then
// the links, the stored history and import.completed with the end of the
// job.
func (r *Runner) apply(ctx context.Context, job store.ImportJob, raw []byte) error {
	var doc export.Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	for _, p := range doc.Projects {
		if slices.Contains(job.AppliedProjects, p.ID) {
			continue
		}
		now := r.Now()
		err := r.DB.InTx(ctx, func(tx *store.Tx) error {
			w := writer{tx: tx, job: job, newID: r.NewID, now: now}
			if err := w.project(ctx, doc, p); err != nil {
				return err
			}
			return tx.MarkProjectImported(ctx, job.ID, p.ID)
		})
		if err != nil {
			return err
		}
	}
	now := r.Now()
	return r.DB.InTx(ctx, func(tx *store.Tx) error {
		w := writer{tx: tx, job: job, newID: r.NewID, now: now}
		if err := w.finish(ctx, doc); err != nil {
			return err
		}
		idConflict := "reject"
		if job.Remap {
			idConflict = "remap"
		}
		if err := w.event(ctx, "import.completed", store.Subject{Kind: "import", ID: job.ID},
			map[string]any{"counts": job.Counts, "id_conflict": idConflict}); err != nil {
			return err
		}
		return tx.FinishImport(ctx, job.ID, "done", job.Counts, nil, now)
	})
}

type writer struct {
	tx    *store.Tx
	job   store.ImportJob
	newID func() string
	now   time.Time
}

// event appends a creation event written by the import: the person who
// started it is the actor, and the event names the import.
func (w writer) event(ctx context.Context, typ string, subject store.Subject, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = w.tx.AppendEvent(ctx, store.NewEvent{ID: w.newID(), Type: typ, SchemaVersion: 1, ActorID: w.job.ActorID, OnBehalfOfID: w.job.OnBehalfOfID,
		Subject: subject, Payload: raw, OccurredAt: w.now, ImportID: w.job.ID})
	return err
}

// project writes one project and everything in it.
func (w writer) project(ctx context.Context, doc export.Document, p wire.Project) error {
	tx := w.tx
	if err := tx.ImportProject(ctx, toProject(p)); err != nil {
		return err
	}
	inProject := func(projectID string) bool { return projectID == p.ID }
	statuses := filter(doc.Statuses, func(s wire.Status) bool { return inProject(s.ProjectID) })
	for _, s := range statuses {
		if err := tx.ImportStatus(ctx, store.Status{ID: s.ID, ProjectID: s.ProjectID, NameKey: s.NameKey, Name: s.Name, Category: s.Category, WIPLimit: s.WIPLimit,
			Position: s.Position, Version: s.Version}, w.now); err != nil {
			return err
		}
	}
	slices.SortFunc(statuses, func(a, b wire.Status) int { return cmp.Compare(a.Position, b.Position) })
	subject := store.Subject{Kind: "project", ID: p.ID, ProjectID: p.ID}
	if err := w.event(ctx, "project.created", subject, map[string]any{"project": p, "statuses": statuses}); err != nil {
		return err
	}
	// Groups first, so every label's group exists.
	labels := filter(doc.Labels, func(l wire.Label) bool { return inProject(l.ProjectID) })
	slices.SortStableFunc(labels, func(a, b wire.Label) int {
		return cmp.Compare(boolInt(a.ParentLabelID != nil), boolInt(b.ParentLabelID != nil))
	})
	for _, l := range labels {
		if err := tx.ImportLabel(ctx, store.Label{ID: l.ID, ProjectID: l.ProjectID, Name: l.Name, ColorToken: l.Color, Description: l.Description,
			ParentLabelID: l.ParentLabelID, Version: l.Version}, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "label.created", store.Subject{Kind: "label", ID: l.ID, ProjectID: p.ID}, map[string]any{"label": l}); err != nil {
			return err
		}
	}
	for _, c := range filter(doc.Cycles, func(c wire.Cycle) bool { return inProject(c.ProjectID) }) {
		starts, ends := date(&c.StartsOn), date(&c.EndsOn)
		if err := tx.ImportCycle(ctx, store.Cycle{ID: c.ID, ProjectID: c.ProjectID, Name: c.Name, StartsOn: *starts, EndsOn: *ends, Goal: c.Goal, Version: c.Version}, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "cycle.created", store.Subject{Kind: "cycle", ID: c.ID, ProjectID: p.ID}, map[string]any{"cycle": c}); err != nil {
			return err
		}
	}
	for _, rel := range filter(doc.Releases, func(r wire.Release) bool { return inProject(r.ProjectID) }) {
		if err := tx.ImportRelease(ctx, store.Release{ID: rel.ID, ProjectID: rel.ProjectID, Name: rel.Name, DescriptionMD: rel.DescriptionMD,
			StartsOn: date(rel.StartsOn), TargetOn: date(rel.TargetOn), ReleasedAt: rel.ReleasedAt, Version: rel.Version}, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "release.created", store.Subject{Kind: "release", ID: rel.ID, ProjectID: p.ID}, map[string]any{"release": rel}); err != nil {
			return err
		}
	}
	items := parentsFirst(filter(doc.Items, func(it wire.Item) bool { return inProject(it.ProjectID) }))
	inItems := map[string]bool{}
	for _, it := range items {
		inItems[it.ID] = true
		if err := tx.ImportItem(ctx, toItem(it)); err != nil {
			return err
		}
		if err := w.event(ctx, "item.created", store.Subject{Kind: "item", ID: it.ID, ProjectID: p.ID}, map[string]any{"item": it}); err != nil {
			return err
		}
	}
	// Top-level comments first, so every reply's parent exists.
	comments := filter(doc.Comments, func(c wire.Comment) bool { return inItems[c.ItemID] })
	slices.SortStableFunc(comments, func(a, b wire.Comment) int {
		return cmp.Compare(boolInt(a.ParentCommentID != nil), boolInt(b.ParentCommentID != nil))
	})
	for _, c := range comments {
		onBehalf := c.AuthorActorID
		if c.OnBehalfOfActorID != nil {
			onBehalf = *c.OnBehalfOfActorID
		}
		if err := tx.ImportComment(ctx, store.Comment{ID: c.ID, ItemID: c.ItemID, ParentID: c.ParentCommentID, ProjectID: p.ID, AuthorID: c.AuthorActorID, OnBehalfOfID: onBehalf,
			BodyMD: c.BodyMD, EditedAt: c.EditedAt, CreatedAt: c.CreatedAt, ResolvedAt: c.ResolvedAt, ResolvedBy: c.ResolvedByActorID}); err != nil {
			return err
		}
		reactions := c.Reactions
		resolvedAt, resolvedBy := c.ResolvedAt, c.ResolvedByActorID
		c.Reactions, c.ResolvedAt, c.ResolvedByActorID = []wire.Reaction{}, nil, nil
		if err := w.event(ctx, "comment.created", store.Subject{Kind: "comment", ID: c.ID, ProjectID: p.ID}, map[string]any{"comment": c}); err != nil {
			return err
		}
		// Reactions keep their order: each is a microsecond after the one
		// before, as the document holds no times for them.
		at := c.CreatedAt
		for _, r := range reactions {
			for _, actor := range r.ActorIDs {
				at = at.Add(time.Microsecond)
				if err := tx.ImportReaction(ctx, c.ID, actor, r.Emoji, at); err != nil {
					return err
				}
				if err := w.event(ctx, "comment.reaction_added", store.Subject{Kind: "comment", ID: c.ID, ProjectID: p.ID},
					map[string]string{"item_id": c.ItemID, "emoji": r.Emoji, "actor_id": actor}); err != nil {
					return err
				}
			}
		}
		if resolvedAt != nil && resolvedBy != nil {
			if err := w.event(ctx, "comment.resolved", store.Subject{Kind: "comment", ID: c.ID, ProjectID: p.ID},
				map[string]any{"item_id": c.ItemID, "resolved_at": resolvedAt.UTC(), "resolved_by_actor_id": *resolvedBy}); err != nil {
				return err
			}
		}
	}
	for _, a := range filter(doc.Attachments, func(a wire.Attachment) bool { return inItems[a.ItemID] }) {
		if err := tx.InsertAttachment(ctx, store.Attachment{ID: a.ID, ItemID: a.ItemID, URL: a.URL, Name: a.Name, MIMEType: a.MIMEType,
			PreviewURL: a.PreviewURL, SourceAppActorID: a.SourceAppActorID, CreatedBy: a.CreatedByActorID, CreatedAt: a.CreatedAt}); err != nil {
			return err
		}
		if err := w.event(ctx, "attachment.added", store.Subject{Kind: "attachment", ID: a.ID, ProjectID: p.ID}, map[string]any{"attachment": a}); err != nil {
			return err
		}
	}
	for _, wl := range filter(doc.Worklogs, func(wl wire.Worklog) bool { return inItems[wl.ItemID] }) {
		spentOn, err := time.Parse(time.DateOnly, wl.SpentOn)
		if err != nil {
			return err
		}
		onBehalf := wl.ActorID
		if wl.OnBehalfOfActorID != nil {
			onBehalf = *wl.OnBehalfOfActorID
		}
		if wl.SpentByActorID == "" {
			// Exported before worklogs said whose time they are.
			wl.SpentByActorID = wl.ActorID
		}
		if err := tx.InsertWorklog(ctx, store.Worklog{ID: wl.ID, ItemID: wl.ItemID, ActorID: wl.ActorID, OnBehalfOfID: onBehalf, SpentByID: wl.SpentByActorID,
			Minutes: wl.Minutes, SpentOn: spentOn, Note: wl.Note, CreatedAt: wl.CreatedAt}); err != nil {
			return err
		}
		if err := w.event(ctx, "worklog.logged", store.Subject{Kind: "worklog", ID: wl.ID, ProjectID: p.ID}, map[string]any{"worklog": wl}); err != nil {
			return err
		}
	}
	for _, u := range filter(doc.ProjectUpdates, func(u wire.ProjectUpdate) bool { return inProject(u.ProjectID) }) {
		onBehalf := u.AuthorActorID
		if u.OnBehalfOfActorID != nil {
			onBehalf = *u.OnBehalfOfActorID
		}
		if err := tx.ImportProjectUpdate(ctx, store.ProjectUpdate{ID: u.ID, ProjectID: u.ProjectID, AuthorID: u.AuthorActorID, OnBehalfOfID: onBehalf,
			Health: u.Health, BodyMD: u.BodyMD, CreatedAt: u.CreatedAt}); err != nil {
			return err
		}
		if err := w.event(ctx, "project_update.posted", store.Subject{Kind: "project_update", ID: u.ID, ProjectID: p.ID}, map[string]any{"update": u}); err != nil {
			return err
		}
	}
	for _, t := range filter(doc.ItemTemplates, func(t wire.ItemTemplate) bool { return inProject(t.ProjectID) }) {
		if err := tx.ImportItemTemplate(ctx, store.ItemTemplate{ID: t.ID, ProjectID: t.ProjectID, Name: t.Name, Title: t.Title, BodyMD: t.BodyMD,
			Priority: t.Priority, Estimate: t.Estimate, StatusID: t.StatusID, AssigneeActorID: t.AssigneeActorID, LabelIDs: t.LabelIDs, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Version: t.Version}); err != nil {
			return err
		}
		if err := w.event(ctx, "item_template.created", store.Subject{Kind: "item_template", ID: t.ID, ProjectID: p.ID}, map[string]any{"item_template": t}); err != nil {
			return err
		}
	}
	for _, l := range filter(doc.ProjectLinks, func(l wire.ProjectLink) bool { return inProject(l.ProjectID) }) {
		if err := tx.InsertProjectLink(ctx, store.ProjectLink{ID: l.ID, ProjectID: l.ProjectID, URL: l.URL, Title: l.Title,
			CreatedByID: l.CreatedByActorID, CreatedAt: l.CreatedAt}); err != nil {
			return err
		}
		if err := w.event(ctx, "project_link.added", store.Subject{Kind: "project_link", ID: l.ID, ProjectID: p.ID}, map[string]any{"link": l}); err != nil {
			return err
		}
	}
	for _, d := range filter(doc.Documents, func(d wire.Document) bool { return inProject(d.ProjectID) }) {
		if err := tx.InsertDocument(ctx, store.Document{ID: d.ID, ProjectID: d.ProjectID, Title: d.Title, BodyMD: d.BodyMD, CreatedByID: d.CreatedByActorID,
			UpdatedByID: d.UpdatedByActorID, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, Version: d.Version}); err != nil {
			return err
		}
		if err := w.event(ctx, "document.created", store.Subject{Kind: "document", ID: d.ID, ProjectID: p.ID}, map[string]any{"document": d}); err != nil {
			return err
		}
	}
	for _, m := range filter(doc.ProjectMembers, func(m export.ProjectMember) bool { return inProject(m.ProjectID) }) {
		if err := tx.AddProjectMember(ctx, m.ProjectID, m.ActorID, w.job.ActorID, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "project.member_added", subject, map[string]any{"actor_id": m.ActorID}); err != nil {
			return err
		}
	}
	for _, g := range filter(doc.ItemAccess, func(g export.ItemAccess) bool { return inItems[g.ItemID] }) {
		if err := tx.ImportItemAccess(ctx, g.ItemID, g.ActorID, w.job.ActorID, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "item.access_granted", store.Subject{Kind: "item", ID: g.ItemID, ProjectID: p.ID}, map[string]any{"actor_id": g.ActorID}); err != nil {
			return err
		}
	}
	for _, pr := range doc.Proposals {
		if proposalProject(pr, doc) != p.ID {
			continue
		}
		if err := tx.ImportProposal(ctx, toProposal(pr, p.ID)); err != nil {
			return err
		}
		if err := w.event(ctx, "proposal.created", store.Subject{Kind: "proposal", ID: pr.ID, ProjectID: p.ID}, map[string]any{"proposal": pr}); err != nil {
			return err
		}
	}
	return tx.FinishImportedProject(ctx, p.ID)
}

// finish writes what spans projects: initiatives, item links, and the
// document's events as history.
func (w writer) finish(ctx context.Context, doc export.Document) error {
	for _, in := range doc.Initiatives {
		var target *time.Time
		if in.TargetOn != nil {
			d, err := time.Parse(time.DateOnly, *in.TargetOn)
			if err != nil {
				return err
			}
			target = &d
		}
		created := in
		created.ProjectIDs = []string{}
		if err := w.tx.ImportInitiative(ctx, store.Initiative{ID: in.ID, Name: in.Name, DescriptionMD: in.DescriptionMD, Status: in.Status,
			LeadActorID: in.LeadActorID, TargetOn: target, ProjectIDs: in.ProjectIDs, CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt, Version: in.Version}, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "initiative.created", store.Subject{Kind: "initiative", ID: in.ID}, map[string]any{"initiative": created}); err != nil {
			return err
		}
		for _, p := range in.ProjectIDs {
			if err := w.event(ctx, "initiative.project_added", store.Subject{Kind: "initiative", ID: in.ID, ProjectID: p}, map[string]any{"project_id": p}); err != nil {
				return err
			}
		}
	}
	items := map[string]wire.Item{}
	for _, it := range doc.Items {
		items[it.ID] = it
	}
	for _, l := range doc.ItemLinks {
		from := items[l.FromItemID]
		if err := w.tx.InsertItemLink(ctx, store.ItemLink{FromItemID: l.FromItemID, ToItemID: l.ToItemID, Kind: l.Kind}, w.now); err != nil {
			return err
		}
		if err := w.event(ctx, "item.link_added", store.Subject{Kind: "item", ID: from.ID, ProjectID: from.ProjectID},
			map[string]any{"to_item_id": l.ToItemID, "kind": l.Kind, "version": from.Version}); err != nil {
			return err
		}
	}
	if doc.Events == nil || len(*doc.Events) == 0 {
		return nil
	}
	proposalItem := map[string]string{}
	for _, p := range doc.Proposals {
		if p.ItemID != nil {
			proposalItem[p.ID] = *p.ItemID
		}
	}
	history := make([]store.ImportedEvent, 0, len(*doc.Events))
	for _, e := range *doc.Events {
		raw, err := json.Marshal(e)
		if err != nil {
			return err
		}
		h := store.ImportedEvent{SubjectID: e.Subject.ID, OccurredAt: e.OccurredAt, Event: raw}
		switch e.Subject.Kind {
		case "item":
			h.ItemID = e.Subject.ID
		case "comment", "attachment":
			h.ItemID = e.Subject.ItemID
		case "proposal":
			h.ItemID = proposalItem[e.Subject.ID]
		}
		if _, ok := items[h.ItemID]; !ok {
			h.ItemID = ""
		}
		history = append(history, h)
	}
	return w.tx.AddImportedEvents(ctx, w.job.ID, history, w.now)
}

func filter[T any](in []T, keep func(T) bool) []T {
	var out []T
	for _, v := range in {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// parentsFirst orders items so that every parent comes before its
// children, keeping document order otherwise.
func parentsFirst(items []wire.Item) []wire.Item {
	byID := map[string]wire.Item{}
	for _, it := range items {
		byID[it.ID] = it
	}
	done := map[string]bool{}
	out := make([]wire.Item, 0, len(items))
	var visit func(it wire.Item, depth int)
	visit = func(it wire.Item, depth int) {
		if done[it.ID] || depth > len(items) {
			return
		}
		if it.ParentItemID != nil {
			if parent, ok := byID[*it.ParentItemID]; ok {
				visit(parent, depth+1)
			}
		}
		if !done[it.ID] {
			done[it.ID] = true
			out = append(out, it)
		}
	}
	for _, it := range items {
		visit(it, 0)
	}
	return out
}

// proposalProject is the project a proposal belongs to: its item's, or for
// a proposed createItem the one its args name.
func proposalProject(p wire.Proposal, doc export.Document) string {
	if p.ItemID != nil {
		for _, it := range doc.Items {
			if it.ID == *p.ItemID {
				return it.ProjectID
			}
		}
		return ""
	}
	var args struct {
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(p.Mutation.Args, &args)
	return args.ProjectID
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func date(s *string) *time.Time {
	if s == nil {
		return nil
	}
	d, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return nil
	}
	return &d
}

func toProject(p wire.Project) store.Project {
	return store.Project{ID: p.ID, Key: p.Key, Name: p.Name, Visibility: p.Visibility, Icon: deref(p.Icon), State: p.State, EstimateScale: p.EstimateScale, Method: p.Method,
		StartsOn: date(p.StartsOn), TargetOn: date(p.TargetOn), DescriptionMD: p.DescriptionMD, LeadActorID: deref(p.LeadActorID),
		Features: p.Features, TeamID: deref(p.TeamID), ArchivedAt: p.ArchivedAt, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, Version: p.Version}
}

func toTeam(t wire.Team) store.Team {
	return store.Team{ID: t.ID, Key: t.Key, Name: t.Name, DescriptionMD: t.DescriptionMD, ColorToken: t.ColorToken, Icon: deref(t.Icon), MemberActorIDs: t.MemberActorIDs,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Version: t.Version}
}

func toItem(it wire.Item) store.Item {
	return store.Item{ID: it.ID, ProjectID: it.ProjectID, Number: it.Number, Title: it.Title, BodyMD: it.BodyMD, StatusID: it.StatusID, Priority: it.Priority,
		AssigneeActorID: deref(it.AssigneeActorID), CycleID: deref(it.CycleID), ReleaseID: deref(it.ReleaseID), ParentItemID: deref(it.ParentItemID),
		StartOn: date(it.StartOn), DueOn: date(it.DueOn), Estimate: it.Estimate, Rank: it.Rank, Confidential: it.Confidential, EmbargoUntil: it.EmbargoUntil,
		LabelIDs: it.LabelIDs, CustomFields: it.CustomFields, Criteria: it.Criteria, CreatedBy: it.CreatedByActorID, CreatedAt: it.CreatedAt, UpdatedAt: it.UpdatedAt, StatusChangedAt: it.StatusChangedAt, Version: it.Version}
}

func toProposal(p wire.Proposal, projectID string) store.Proposal {
	out := store.Proposal{ID: p.ID, ProjectID: projectID, ItemID: deref(p.ItemID), ProposerID: p.ProposerActorID, OnBehalfOfID: p.ProposerActorID,
		MutationName: p.Mutation.Name, MutationVersion: p.Mutation.Version, MutationArgs: p.Mutation.Args, Evidence: p.Evidence, RationaleMD: p.RationaleMD,
		Status: p.Status, ReviewedBy: deref(p.ReviewedByActorID), ReviewedAt: p.ReviewedAt, CreatedAt: p.CreatedAt}
	if p.OnBehalfOfActorID != nil {
		out.OnBehalfOfID = *p.OnBehalfOfActorID
	}
	if p.Mutation.Base != nil {
		out.BaseItemVersion = p.Mutation.Base.ItemVersion
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
