package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestImportJobs(t *testing.T) {
	ctx := context.Background()
	db := migratedWorkspace(t)
	const id = "0193a5e0-0000-7000-8000-0000000f1001"
	job := ImportJob{ID: id, ActorID: humanID, OnBehalfOfID: humanID, DryRun: true, Remap: true, ActorMap: map[string]string{agentID: agentID}, CreatedAt: testTime}
	if err := db.InTx(ctx, func(tx *Tx) error { return tx.InsertImport(ctx, job, []byte("upload")) }); err != nil {
		t.Fatal(err)
	}
	got, err := db.GetImport(ctx, id)
	if err != nil || got.Status != "validating" || !got.DryRun || !got.Remap || got.ActorMap[agentID] != agentID || string(got.Problems) != "[]" ||
		len(got.Counts) != 0 || got.FinishedAt != nil {
		t.Fatalf("GetImport = %+v, %v", got, err)
	}
	if doc, err := db.ImportDocument(ctx, id); err != nil || string(doc) != "upload" {
		t.Fatalf("document = %q, %v", doc, err)
	}

	// One server works on a job at a time, until its lease runs out.
	claimed, err := db.ClaimImport(ctx, testTime, time.Minute)
	if err != nil || claimed.ID != id || claimed.Attempts != 1 {
		t.Fatalf("claim = %+v, %v", claimed, err)
	}
	if _, err := db.ClaimImport(ctx, testTime.Add(30*time.Second), time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("leased job claimed again: %v", err)
	}
	if again, err := db.ClaimImport(ctx, testTime.Add(time.Minute), time.Minute); err != nil || again.Attempts != 2 {
		t.Fatalf("expired lease = %+v, %v", again, err)
	}

	const project = "0193a5e0-0000-7000-8000-0000000f2001"
	err = db.InTx(ctx, func(tx *Tx) error {
		if err := tx.StartApplyingImport(ctx, id, []byte("prepared"), map[string]int{"items": 2}); err != nil {
			return err
		}
		return tx.MarkProjectImported(ctx, id, project)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetImport(ctx, id)
	if doc, _ := db.ImportDocument(ctx, id); got.Status != "applying" || string(doc) != "prepared" || got.Counts["items"] != 2 || !slices.Equal(got.AppliedProjects, []string{project}) {
		t.Fatalf("applying = %+v %q", got, doc)
	}

	problems := json.RawMessage(`[{"reason_key":"import.invalid","pointer":"/items"}]`)
	if err := db.FinishImport(ctx, id, "failed", nil, problems, testTime.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, _ = db.GetImport(ctx, id)
	if got.Status != "failed" || got.FinishedAt == nil || !got.FinishedAt.Equal(testTime.Add(time.Hour)) || len(got.Problems) < 10 {
		t.Fatalf("finished = %+v", got)
	}
	if _, err := db.ImportDocument(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("document kept after finishing: %v", err)
	}
	if _, err := db.ClaimImport(ctx, testTime.Add(2*time.Hour), time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("finished job claimed: %v", err)
	}
	if _, err := db.GetImport(ctx, "0193a5e0-0000-7000-8000-0000000f1999"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown import = %v", err)
	}
}

func TestImportWrites(t *testing.T) {
	ctx := context.Background()
	db := workSchemaDB(t)
	const (
		importID = "0193a5e0-0000-7000-8000-0000000f1002"
		person   = "0193a5e0-0000-7000-8000-0000000f3001"
		team     = "0193a5e0-0000-7000-8000-0000000f3002"
		project  = "0193a5e0-0000-7000-8000-0000000f3003"
		status   = "0193a5e0-0000-7000-8000-0000000f3004"
		label    = "0193a5e0-0000-7000-8000-0000000f3005"
		cycle    = "0193a5e0-0000-7000-8000-0000000f3006"
		release  = "0193a5e0-0000-7000-8000-0000000f3007"
		parent   = "0193a5e0-0000-7000-8000-0000000f3008"
		child    = "0193a5e0-0000-7000-8000-0000000f3009"
		comment  = "0193a5e0-0000-7000-8000-0000000f300a"
		attach   = "0193a5e0-0000-7000-8000-0000000f300b"
		proposal = "0193a5e0-0000-7000-8000-0000000f300c"
	)
	created := testTime.Add(-90 * 24 * time.Hour)
	updated := created.Add(48 * time.Hour)
	now := testTime
	day := func(s string) *time.Time {
		d, _ := time.Parse(time.DateOnly, s)
		return &d
	}
	estimate := 5
	if err := db.InTx(ctx, func(tx *Tx) error {
		return tx.InsertImport(ctx, ImportJob{ID: importID, ActorID: humanID, OnBehalfOfID: humanID, CreatedAt: now}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	err := db.InTx(ctx, func(tx *Tx) error {
		steps := []func() error{
			func() error { return tx.ImportActor(ctx, person, "Ana", now) },
			func() error {
				return tx.ImportTeam(ctx, Team{ID: team, Key: "CORE", Name: "Core", ColorToken: "teal", MemberActorIDs: []string{person, agentID},
					CreatedAt: created, UpdatedAt: updated, Version: 4}, humanID, now)
			},
			func() error {
				return tx.ImportProject(ctx, Project{ID: project, Key: "OLD", Name: "Old", Visibility: "private", LeadActorID: person, Features: []string{"releases"},
					TeamID: team, ArchivedAt: &updated, CreatedAt: created, UpdatedAt: updated, Version: 6})
			},
			func() error {
				return tx.ImportStatus(ctx, Status{ID: status, ProjectID: project, Name: new("Doing"), Category: "in_progress", Position: 2, Version: 3}, now)
			},
			func() error {
				return tx.ImportLabel(ctx, Label{ID: label, ProjectID: project, Name: "Bug", ColorToken: "red", Version: 2}, now)
			},
			func() error {
				return tx.ImportCycle(ctx, Cycle{ID: cycle, ProjectID: project, Name: "C1", StartsOn: *day("2026-09-01"), EndsOn: *day("2026-09-14"), Version: 2}, now)
			},
			func() error {
				return tx.ImportRelease(ctx, Release{ID: release, ProjectID: project, Name: "1.0", TargetOn: day("2026-10-01"), ReleasedAt: &updated, Version: 5}, now)
			},
			func() error {
				return tx.ImportItem(ctx, Item{ID: parent, ProjectID: project, Number: 41, Title: "Parent", StatusID: status, Priority: 2, AssigneeActorID: person,
					CycleID: cycle, ReleaseID: release, StartOn: day("2026-09-02"), DueOn: day("2026-09-10"), Estimate: &estimate, Rank: "b5",
					LabelIDs: []string{label}, CustomFields: map[string]map[string]any{"com.example.app": {"points": 3.0}},
					Criteria:  []Criterion{{ID: "0193a5e0-0000-7000-8000-0000000000c1", Text: "Works", Met: true}, {ID: "0193a5e0-0000-7000-8000-0000000000c2", Text: "Documented"}},
					CreatedBy: person, CreatedAt: created, UpdatedAt: updated, Version: 9})
			},
			func() error {
				return tx.ImportItem(ctx, Item{ID: child, ProjectID: project, Number: 7, Title: "Child", StatusID: status, ParentItemID: parent, Rank: "c",
					Confidential: true, CreatedBy: agentID, CreatedAt: created, UpdatedAt: created, Version: 1})
			},
			func() error {
				return tx.InsertItemLink(ctx, ItemLink{FromItemID: parent, ToItemID: child, Kind: "blocks"}, now)
			},
			func() error {
				return tx.ImportComment(ctx, Comment{ID: comment, ItemID: parent, AuthorID: agentID, OnBehalfOfID: person, BodyMD: "Done", EditedAt: &updated, CreatedAt: created, Version: 2})
			},
			func() error {
				return tx.InsertAttachment(ctx, Attachment{ID: attach, ItemID: parent, URL: "https://example.com/a", Name: "a", CreatedBy: person, CreatedAt: created})
			},
			func() error { return tx.AddProjectMember(ctx, project, person, humanID, now) },
			func() error { return tx.ImportItemAccess(ctx, child, person, humanID, now) },
			func() error {
				return tx.ImportProposal(ctx, Proposal{ID: proposal, ProjectID: project, ItemID: parent, ProposerID: agentID, OnBehalfOfID: person,
					MutationName: "setStatus", MutationVersion: 1, MutationArgs: json.RawMessage(`{"item_id":"` + parent + `"}`), Status: "approved",
					ReviewedBy: humanID, ReviewedAt: &updated, CreatedAt: created})
			},
			func() error { return tx.FinishImportedProject(ctx, project) },
			func() error {
				_, err := tx.AppendEvent(ctx, NewEvent{ID: "0193a5e0-0000-7000-8000-0000000f4001", Type: "item.created", SchemaVersion: 1, ActorID: humanID,
					OnBehalfOfID: humanID, Subject: Subject{Kind: "item", ID: parent, ProjectID: project}, Payload: json.RawMessage(`{}`), OccurredAt: now, ImportID: importID})
				return err
			},
			func() error {
				return tx.AddImportedEvents(ctx, importID, []ImportedEvent{
					{SubjectID: parent, ItemID: parent, OccurredAt: created, Event: json.RawMessage(`{"type":"item.created"}`)},
					{SubjectID: project, OccurredAt: created, Event: json.RawMessage(`{"type":"project.created"}`)},
				}, now)
			},
		}
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	v := Viewer{ActorID: humanID, PrincipalID: humanID, Role: "owner", AllScopes: true, Now: now}
	d, err := db.ReadExport(ctx, v, []string{project}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Projects) != 1 || len(d.Items) != 2 || len(d.Comments) != 1 || len(d.Attachments) != 1 || len(d.Proposals) != 1 || len(d.Teams) != 1 ||
		len(d.ItemLinks) != 1 || len(d.ProjectMembers) != 1 || len(d.ItemAccess) != 1 || len(d.Releases) != 1 || len(d.Cycles) != 1 {
		t.Fatalf("read back %+v", d)
	}
	p := d.Projects[0]
	if p.Version != 6 || !p.CreatedAt.Equal(created) || !p.UpdatedAt.Equal(updated) || p.ArchivedAt == nil || p.LeadActorID != person || p.TeamID != team ||
		!slices.Equal(p.Features, []string{"releases"}) {
		t.Fatalf("project = %+v", p)
	}
	byID := map[string]Item{}
	for _, it := range d.Items {
		byID[it.ID] = it
	}
	it := byID[parent]
	if it.Number != 41 || it.Version != 9 || it.Rank != "b5" || !it.UpdatedAt.Equal(updated) || it.AssigneeActorID != person || *it.Estimate != 5 ||
		!slices.Equal(it.LabelIDs, []string{label}) || it.CustomFields["com.example.app"]["points"] != 3.0 ||
		len(it.Criteria) != 2 || it.Criteria[0].Text != "Works" || !it.Criteria[0].Met || it.Criteria[1].Met {
		t.Fatalf("parent = %+v", it)
	}
	if c := byID[child]; c.ParentItemID != parent || !c.Confidential || c.CreatedBy != agentID {
		t.Fatalf("child = %+v", c)
	}
	if c := d.Comments[0]; c.Version != 2 || c.OnBehalfOfID != person || c.EditedAt == nil {
		t.Fatalf("comment = %+v", c)
	}
	if pr := d.Proposals[0]; pr.Status != "approved" || pr.ReviewedBy != humanID {
		t.Fatalf("proposal = %+v", pr)
	}
	if tm := d.Teams[0]; tm.Version != 4 || !slices.Equal(tm.MemberActorIDs, []string{person, agentID}) && !slices.Equal(tm.MemberActorIDs, []string{agentID, person}) {
		t.Fatalf("team = %+v", tm)
	}
	if s := d.Statuses; len(s) != 1 || s[0].Version != 3 || *s[0].Name != "Doing" {
		t.Fatalf("statuses = %+v", s)
	}
	if len(d.Events) != 1 || d.Events[0].ImportID != importID {
		t.Fatalf("events = %+v", d.Events)
	}

	// The imported person is disabled and has no account.
	a, err := db.GetActor(ctx, person)
	if err != nil || a.Kind != "human" || a.Status != "disabled" || a.AccountID != "" || a.DisplayName != "Ana" {
		t.Fatalf("actor = %+v, %v", a, err)
	}
	// ...and an active human without an account is still refused.
	if _, err := db.pool.Exec(ctx, `UPDATE actors SET status = 'active' WHERE id = $1`, person); pgCode(err) != "23514" {
		t.Fatalf("active human without an account: %v", err)
	}
	// Numbering continues after the highest imported number.
	var next int
	if err := db.pool.QueryRow(ctx, `SELECT next_item_number FROM projects WHERE id = $1`, project).Scan(&next); err != nil || next != 42 {
		t.Fatalf("next number = %d, %v", next, err)
	}
	var history int
	if err := db.pool.QueryRow(ctx, `SELECT count(*) FROM imported_events WHERE import_id = $1 AND item_id = $2`, importID, parent).Scan(&history); err != nil || history != 1 {
		t.Fatalf("history = %d, %v", history, err)
	}

	// Lookups find what is already there.
	if err := db.InTx(ctx, func(tx *Tx) error {
		return tx.InsertInitiative(ctx, Initiative{ID: "0193a5e0-0000-7000-8000-0000000f3ffd", Name: "Launch", Status: "planned", CreatedAt: now, UpdatedAt: now})
	}); err != nil {
		t.Fatal(err)
	}
	ex, err := db.LookUpImport(ctx, []string{project, comment, "0193a5e0-0000-7000-8000-0000000f3fff"}, []string{"OLD", "NEW"}, []string{"CORE", "X"},
		[]string{"launch", "mobile"}, []string{person, agentID, "0193a5e0-0000-7000-8000-0000000f3ffe"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ex.IDs) != 2 || !ex.IDs[project] || !ex.IDs[comment] || len(ex.ProjectKeys) != 1 || !ex.ProjectKeys["OLD"] || len(ex.TeamKeys) != 1 ||
		len(ex.InitiativeNames) != 1 || !ex.InitiativeNames["launch"] || len(ex.Actors) != 2 || ex.Actors[person] != "human" || ex.Actors[agentID] != "agent" {
		t.Fatalf("lookups = %+v", ex)
	}
}
