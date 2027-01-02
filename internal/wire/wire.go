// Package wire holds the JSON shapes of the public contract
// (components.schemas in specs/openapi/v1.yaml) that the API responses and
// event payloads share. Field names and nullability follow the spec.
package wire

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// Project is the Project schema.
type Project struct {
	ID         string `json:"id"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
	// Icon is one emoji, or null for the default icon.
	Icon *string `json:"icon"`
	// State is planned, active, paused, completed or cancelled.
	State string `json:"state"`
	// EstimateScale is points, fibonacci, tshirt or hours.
	EstimateScale string `json:"estimate_scale"`
	// Method is scrum, kanban or relay.
	Method string `json:"method"`
	// StartsOn and TargetOn are the planned days, as YYYY-MM-DD.
	StartsOn *string `json:"starts_on"`
	TargetOn *string `json:"target_on"`
	// DescriptionMD, LeadActorID and Features describe the project.
	DescriptionMD string     `json:"description_md"`
	LeadActorID   *string    `json:"lead_actor_id"`
	Features      []string   `json:"features"`
	TeamID        *string    `json:"team_id"`
	ArchivedAt    *time.Time `json:"archived_at"`
	Version       int64      `json:"version"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func features(f []string) []string {
	if f == nil {
		return []string{}
	}
	return f
}

// FromProject converts a store project.
func FromProject(p store.Project) Project {
	return Project{ID: p.ID, Key: p.Key, Name: p.Name, Visibility: p.Visibility, Icon: Nullable(p.Icon), State: p.State, EstimateScale: p.EstimateScale, Method: p.Method,
		StartsOn: DatePtr(p.StartsOn), TargetOn: DatePtr(p.TargetOn), DescriptionMD: p.DescriptionMD,
		LeadActorID: Nullable(p.LeadActorID), Features: features(p.Features), TeamID: Nullable(p.TeamID), ArchivedAt: utcPtr(p.ArchivedAt), Version: p.Version, CreatedAt: p.CreatedAt.UTC(), UpdatedAt: p.UpdatedAt.UTC()}
}

// Status is the Status schema.
type Status struct {
	ID        string  `json:"id"`
	ProjectID string  `json:"project_id"`
	NameKey   *string `json:"name_key"`
	Name      *string `json:"name"`
	Category  string  `json:"category"`
	Position  int     `json:"position"`
	// WIPLimit is how many items the status should hold at most, or nil.
	WIPLimit *int  `json:"wip_limit"`
	Version  int64 `json:"version"`
}

// FromStatus converts a store status.
func FromStatus(s store.Status) Status {
	return Status{ID: s.ID, ProjectID: s.ProjectID, NameKey: s.NameKey, Name: s.Name, Category: s.Category, Position: s.Position, WIPLimit: s.WIPLimit, Version: s.Version}
}

// Label is the Label schema.
type Label struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	// Description says what the label means; empty when not described.
	Description string `json:"description"`
	// ParentLabelID is the label group this label belongs to, or nil.
	ParentLabelID *string `json:"parent_label_id"`
	Version       int64   `json:"version"`
}

// FromLabel converts a store label.
func FromLabel(l store.Label) Label {
	return Label{ID: l.ID, ProjectID: l.ProjectID, Name: l.Name, Color: l.ColorToken, Description: l.Description, ParentLabelID: l.ParentLabelID,
		Version: l.Version}
}

// Cycle is the Cycle schema.
type Cycle struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	StartsOn  string `json:"starts_on"`
	EndsOn    string `json:"ends_on"`
	// Goal says what the cycle sets out to achieve; empty when it has none.
	Goal    string `json:"goal"`
	Version int64  `json:"version"`
}

// Release is the Release schema.
type Release struct {
	ID            string     `json:"id"`
	ProjectID     string     `json:"project_id"`
	Name          string     `json:"name"`
	DescriptionMD string     `json:"description_md"`
	StartsOn      *string    `json:"starts_on"`
	TargetOn      *string    `json:"target_on"`
	ReleasedAt    *time.Time `json:"released_at"`
	Version       int64      `json:"version"`
}

// FromRelease converts a store release.
func FromRelease(r store.Release) Release {
	return Release{ID: r.ID, ProjectID: r.ProjectID, Name: r.Name, DescriptionMD: r.DescriptionMD, StartsOn: DatePtr(r.StartsOn),
		TargetOn: DatePtr(r.TargetOn), ReleasedAt: utcPtr(r.ReleasedAt), Version: r.Version}
}

// FromCycle converts a store cycle.
func FromCycle(c store.Cycle) Cycle {
	return Cycle{ID: c.ID, ProjectID: c.ProjectID, Name: c.Name, StartsOn: c.StartsOn.Format(time.DateOnly), EndsOn: c.EndsOn.Format(time.DateOnly), Goal: c.Goal, Version: c.Version}
}

// Item is the Item schema. Optional references are null, not omitted.
type Item struct {
	ID              string                    `json:"id"`
	ProjectID       string                    `json:"project_id"`
	Number          int                       `json:"number"`
	Title           string                    `json:"title"`
	BodyMD          string                    `json:"body_md"`
	StatusID        string                    `json:"status_id"`
	Priority        int                       `json:"priority"`
	AssigneeActorID *string                   `json:"assignee_actor_id"`
	CycleID         *string                   `json:"cycle_id"`
	ReleaseID       *string                   `json:"release_id"`
	ParentItemID    *string                   `json:"parent_item_id"`
	StartOn         *string                   `json:"start_on"`
	DueOn           *string                   `json:"due_on"`
	Estimate        *int                      `json:"estimate"`
	LabelIDs        []string                  `json:"label_ids"`
	CustomFields    map[string]map[string]any `json:"custom_fields"`
	Criteria        []store.Criterion         `json:"criteria"`
	Rank            string                    `json:"rank"`
	Confidential    bool                      `json:"confidential"`
	EmbargoUntil    *time.Time                `json:"embargo_until"`
	ArchivedAt      *time.Time                `json:"archived_at"`
	// ClaimedByActorID holds a claim on the item until ClaimExpiresAt;
	// both are null without one. A lapsed claim may still be shown.
	ClaimedByActorID *string    `json:"claimed_by_actor_id"`
	ClaimExpiresAt   *time.Time `json:"claim_expires_at"`
	// Recurrence is how the item repeats, or null.
	Recurrence       *store.Recurrence `json:"recurrence"`
	Version          int64             `json:"version"`
	CreatedByActorID string            `json:"created_by_actor_id"`
	CreatedAt        time.Time         `json:"created_at"`
	UpdatedAt        time.Time         `json:"updated_at"`
	// StatusChangedAt is when the item entered its current status.
	StatusChangedAt time.Time `json:"status_changed_at"`
}

// DatePtr formats a date as YYYY-MM-DD, or returns nil for nil.
func DatePtr(d *time.Time) *string {
	if d == nil {
		return nil
	}
	s := d.Format(time.DateOnly)
	return &s
}

// Nullable returns nil for an empty string.
func Nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// FromItem converts a store item.
func FromItem(it store.Item) Item {
	labels := it.LabelIDs
	if labels == nil {
		labels = []string{}
	}
	custom := it.CustomFields
	if custom == nil {
		custom = map[string]map[string]any{}
	}
	criteria := it.Criteria
	if criteria == nil {
		criteria = []store.Criterion{}
	}
	return Item{
		ID: it.ID, ProjectID: it.ProjectID, Number: it.Number, Title: it.Title, BodyMD: it.BodyMD, StatusID: it.StatusID,
		Priority: it.Priority, AssigneeActorID: Nullable(it.AssigneeActorID), CycleID: Nullable(it.CycleID), ReleaseID: Nullable(it.ReleaseID),
		ParentItemID: Nullable(it.ParentItemID), StartOn: DatePtr(it.StartOn), DueOn: DatePtr(it.DueOn), Estimate: it.Estimate, LabelIDs: labels, CustomFields: custom, Criteria: criteria, Rank: it.Rank, Confidential: it.Confidential,
		EmbargoUntil: utcPtr(it.EmbargoUntil), ArchivedAt: utcPtr(it.ArchivedAt),
		ClaimedByActorID: Nullable(it.ClaimedBy), ClaimExpiresAt: utcPtr(it.ClaimExpiresAt), Recurrence: it.Recurrence, Version: it.Version, CreatedByActorID: it.CreatedBy, CreatedAt: it.CreatedAt.UTC(), UpdatedAt: it.UpdatedAt.UTC(),
		StatusChangedAt: it.StatusChangedAt.UTC(),
	}
}

// ItemLink is the ItemLink schema.
type ItemLink struct {
	FromItemID string `json:"from_item_id"`
	ToItemID   string `json:"to_item_id"`
	Kind       string `json:"kind"`
}

// Attachment is the Attachment schema.
type Attachment struct {
	ID               string    `json:"id"`
	ItemID           string    `json:"item_id"`
	URL              string    `json:"url"`
	Name             string    `json:"name"`
	MIMEType         *string   `json:"mime_type"`
	PreviewURL       *string   `json:"preview_url"`
	SourceAppActorID *string   `json:"source_app_actor_id"`
	CreatedByActorID string    `json:"created_by_actor_id"`
	CreatedAt        time.Time `json:"created_at"`
}

// FromAttachment converts a store attachment.
func FromAttachment(a store.Attachment) Attachment {
	return Attachment{ID: a.ID, ItemID: a.ItemID, URL: a.URL, Name: a.Name, MIMEType: a.MIMEType, PreviewURL: a.PreviewURL,
		SourceAppActorID: a.SourceAppActorID, CreatedByActorID: a.CreatedBy, CreatedAt: a.CreatedAt.UTC()}
}

// ProposedMutation is the ProposedMutation schema.
type ProposedMutation struct {
	Name    string          `json:"name"`
	Version int             `json:"version"`
	Args    json.RawMessage `json:"args"`
	Base    *MutationBase   `json:"base,omitempty"`
}

// MutationBase is the MutationBase schema.
type MutationBase struct {
	ItemVersion *int64 `json:"item_version,omitempty"`
}

// Proposal is the Proposal schema.
type Proposal struct {
	ID                string           `json:"id"`
	ItemID            *string          `json:"item_id"`
	ProposerActorID   string           `json:"proposer_actor_id"`
	OnBehalfOfActorID *string          `json:"on_behalf_of_actor_id"`
	Mutation          ProposedMutation `json:"mutation"`
	RationaleMD       *string          `json:"rationale_md"`
	Evidence          json.RawMessage  `json:"evidence,omitempty"`
	Status            string           `json:"status"`
	ReviewedByActorID *string          `json:"reviewed_by_actor_id"`
	ReviewedAt        *time.Time       `json:"reviewed_at"`
	CreatedAt         time.Time        `json:"created_at"`
}

// FromProposal converts a store proposal. on_behalf_of_actor_id is null
// when the proposer acted for itself.
func FromProposal(p store.Proposal) Proposal {
	w := Proposal{
		ID: p.ID, ProposerActorID: p.ProposerID, RationaleMD: p.RationaleMD, Evidence: p.Evidence,
		Status: p.Status, ReviewedAt: utcPtr(p.ReviewedAt), CreatedAt: p.CreatedAt.UTC(),
		Mutation: ProposedMutation{Name: p.MutationName, Version: p.MutationVersion, Args: p.MutationArgs},
	}
	if p.ItemID != "" {
		w.ItemID = &p.ItemID
	}
	if p.OnBehalfOfID != "" && p.OnBehalfOfID != p.ProposerID {
		w.OnBehalfOfActorID = &p.OnBehalfOfID
	}
	if p.ReviewedBy != "" {
		w.ReviewedByActorID = &p.ReviewedBy
	}
	if p.BaseItemVersion != nil {
		w.Mutation.Base = &MutationBase{ItemVersion: p.BaseItemVersion}
	}
	return w
}

// ChangeSet is the ChangeSet schema. on_behalf_of_actor_id is null when
// the author acted for itself.
type ChangeSet struct {
	ID                string            `json:"id"`
	Title             string            `json:"title"`
	RationaleMD       *string           `json:"rationale_md"`
	AuthorActorID     string            `json:"author_actor_id"`
	OnBehalfOfActorID *string           `json:"on_behalf_of_actor_id"`
	Status            string            `json:"status"`
	Steps             json.RawMessage   `json:"steps"`
	Aliases           map[string]string `json:"aliases"`
	Evidence          json.RawMessage   `json:"evidence,omitempty"`
	Source            *ChangeSetSource  `json:"source"`
	AppliedByActorID  *string           `json:"applied_by_actor_id"`
	AppliedAt         *time.Time        `json:"applied_at"`
	AppliedConfigVer  *int64            `json:"applied_config_version"`
	RevertsID         *string           `json:"reverts_change_set_id"`
	InverseSteps      json.RawMessage   `json:"inverse_steps"`
	AppliedSteps      json.RawMessage   `json:"applied_steps"`
	CreatedAt         time.Time         `json:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at"`
	Version           int64             `json:"version"`
}

// ChangeSetSource is the ChangeSetSource schema.
type ChangeSetSource struct {
	PlaybookID      string          `json:"playbook_id"`
	PlaybookVersion string          `json:"playbook_version"`
	Answers         json.RawMessage `json:"answers"`
}

// FromChangeSet converts a store change set.
func FromChangeSet(c store.ChangeSet) ChangeSet {
	w := ChangeSet{
		ID: c.ID, Title: c.Title, RationaleMD: c.RationaleMD, AuthorActorID: c.AuthorID, Status: c.Status,
		Steps: c.Steps, Aliases: map[string]string{}, Evidence: c.Evidence,
		AppliedAt: utcPtr(c.AppliedAt), AppliedConfigVer: c.AppliedConfigVersion,
		CreatedAt: c.CreatedAt.UTC(), UpdatedAt: c.UpdatedAt.UTC(), Version: c.Version,
	}
	if len(c.Aliases) > 0 {
		_ = json.Unmarshal(c.Aliases, &w.Aliases)
	}
	if c.OnBehalfOfID != "" && c.OnBehalfOfID != c.AuthorID {
		w.OnBehalfOfActorID = &c.OnBehalfOfID
	}
	if len(c.Source) > 0 {
		var s ChangeSetSource
		if json.Unmarshal(c.Source, &s) == nil {
			w.Source = &s
		}
	}
	if c.AppliedBy != "" {
		w.AppliedByActorID = &c.AppliedBy
	}
	if c.RevertsID != "" {
		w.RevertsID = &c.RevertsID
	}
	w.InverseSteps = json.RawMessage("null")
	if len(c.InverseSteps) > 0 {
		w.InverseSteps = c.InverseSteps
	}
	w.AppliedSteps = json.RawMessage("null")
	if len(c.AppliedSteps) > 0 {
		w.AppliedSteps = c.AppliedSteps
	}
	return w
}

// Settings is the WorkspaceSettings schema.
type Settings struct {
	Name          *string   `json:"name"`
	DefaultLocale string    `json:"default_locale"`
	Timezone      string    `json:"timezone"`
	WeekStartsOn  string    `json:"week_starts_on"`
	Version       int64     `json:"version"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// FromSettings converts the store's workspace settings.
func FromSettings(s store.Settings) Settings {
	return Settings{Name: s.Name, DefaultLocale: s.DefaultLocale, Timezone: s.Timezone, WeekStartsOn: s.WeekStartsOn, Version: s.Version, UpdatedAt: s.UpdatedAt.UTC()}
}

// Comment is the Comment schema. on_behalf_of_actor_id is null when the
// author acted for itself.
type Comment struct {
	ID                string     `json:"id"`
	ItemID            string     `json:"item_id"`
	ParentCommentID   *string    `json:"parent_comment_id"`
	AuthorActorID     string     `json:"author_actor_id"`
	OnBehalfOfActorID *string    `json:"on_behalf_of_actor_id"`
	BodyMD            string     `json:"body_md"`
	CreatedAt         time.Time  `json:"created_at"`
	EditedAt          *time.Time `json:"edited_at"`
	Reactions         []Reaction `json:"reactions"`
	// ResolvedAt and ResolvedByActorID are set while a top-level
	// comment's thread is resolved.
	ResolvedAt        *time.Time `json:"resolved_at"`
	ResolvedByActorID *string    `json:"resolved_by_actor_id"`
}

// Reaction is one emoji on a comment with the actors who reacted with
// it, earliest first.
type Reaction struct {
	Emoji    string   `json:"emoji"`
	ActorIDs []string `json:"actor_ids"`
}

// ProjectUpdate is a post on how a project is going
// (specs/openapi/v1.yaml ProjectUpdate).
type ProjectUpdate struct {
	ID                string    `json:"id"`
	ProjectID         string    `json:"project_id"`
	AuthorActorID     string    `json:"author_actor_id"`
	OnBehalfOfActorID *string   `json:"on_behalf_of_actor_id"`
	Health            string    `json:"health"`
	BodyMD            string    `json:"body_md"`
	CreatedAt         time.Time `json:"created_at"`
}

// Document is a long-form page that belongs to a project
// (specs/openapi/v1.yaml Document).
type Document struct {
	ID               string    `json:"id"`
	ProjectID        string    `json:"project_id"`
	Title            string    `json:"title"`
	BodyMD           string    `json:"body_md"`
	CreatedByActorID string    `json:"created_by_actor_id"`
	UpdatedByActorID string    `json:"updated_by_actor_id"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	Version          int64     `json:"version"`
}

// Worklog is time spent on an item (specs/openapi/v1.yaml Worklog).
type Worklog struct {
	ID                string  `json:"id"`
	ItemID            string  `json:"item_id"`
	ActorID           string  `json:"actor_id"`
	OnBehalfOfActorID *string `json:"on_behalf_of_actor_id"`
	// SpentByActorID is empty only in exports from before it existed.
	SpentByActorID string    `json:"spent_by_actor_id,omitempty"`
	Minutes        int       `json:"minutes"`
	SpentOn        string    `json:"spent_on"`
	Note           string    `json:"note"`
	CreatedAt      time.Time `json:"created_at"`
}

// WorkTimer is a person's running timer (specs/openapi/v1.yaml WorkTimer).
type WorkTimer struct {
	ItemID    string    `json:"item_id"`
	StartedAt time.Time `json:"started_at"`
}

// FromWorkTimer converts a store timer.
func FromWorkTimer(t store.WorkTimer) WorkTimer {
	return WorkTimer{ItemID: t.ItemID, StartedAt: t.StartedAt.UTC()}
}

// FromWorklog converts a store worklog.
func FromWorklog(w store.Worklog) Worklog {
	out := Worklog{ID: w.ID, ItemID: w.ItemID, ActorID: w.ActorID, SpentByActorID: w.SpentByID, Minutes: w.Minutes, SpentOn: w.SpentOn.Format(time.DateOnly), Note: w.Note, CreatedAt: w.CreatedAt.UTC()}
	if w.OnBehalfOfID != w.ActorID {
		out.OnBehalfOfActorID = &w.OnBehalfOfID
	}
	return out
}

// ProjectLink is a web page a project points to
// (specs/openapi/v1.yaml ProjectLink).
type ProjectLink struct {
	ID               string    `json:"id"`
	ProjectID        string    `json:"project_id"`
	URL              string    `json:"url"`
	Title            string    `json:"title"`
	CreatedByActorID string    `json:"created_by_actor_id"`
	CreatedAt        time.Time `json:"created_at"`
}

// FromProjectLink converts a store project link.
func FromProjectLink(l store.ProjectLink) ProjectLink {
	return ProjectLink{ID: l.ID, ProjectID: l.ProjectID, URL: l.URL, Title: l.Title, CreatedByActorID: l.CreatedByID, CreatedAt: l.CreatedAt.UTC()}
}

// FromDocument converts a store document.
func FromDocument(d store.Document) Document {
	return Document{ID: d.ID, ProjectID: d.ProjectID, Title: d.Title, BodyMD: d.BodyMD, CreatedByActorID: d.CreatedByID,
		UpdatedByActorID: d.UpdatedByID, CreatedAt: d.CreatedAt.UTC(), UpdatedAt: d.UpdatedAt.UTC(), Version: d.Version}
}

// FromProjectUpdate converts a store project update.
func FromProjectUpdate(u store.ProjectUpdate) ProjectUpdate {
	w := ProjectUpdate{ID: u.ID, ProjectID: u.ProjectID, AuthorActorID: u.AuthorID, Health: u.Health, BodyMD: u.BodyMD, CreatedAt: u.CreatedAt.UTC()}
	if u.OnBehalfOfID != u.AuthorID {
		w.OnBehalfOfActorID = &u.OnBehalfOfID
	}
	return w
}

// FromComment converts a store comment.
func FromComment(c store.Comment) Comment {
	w := Comment{ID: c.ID, ItemID: c.ItemID, ParentCommentID: c.ParentID, AuthorActorID: c.AuthorID, BodyMD: c.BodyMD, CreatedAt: c.CreatedAt.UTC(), EditedAt: utcPtr(c.EditedAt),
		Reactions: make([]Reaction, 0, len(c.Reactions)), ResolvedAt: utcPtr(c.ResolvedAt), ResolvedByActorID: c.ResolvedBy}
	for _, r := range c.Reactions {
		w.Reactions = append(w.Reactions, Reaction{Emoji: r.Emoji, ActorIDs: r.ActorIDs})
	}
	if c.OnBehalfOfID != c.AuthorID {
		w.OnBehalfOfActorID = &c.OnBehalfOfID
	}
	return w
}

// Actor is the Actor schema.
type Actor struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	Erased      bool   `json:"erased,omitempty"` // the person's data was erased
}

// FromActor converts an actor.
func FromActor(a store.Actor) Actor {
	return Actor{ID: a.ID, Kind: a.Kind, DisplayName: a.DisplayName, Erased: a.Erased}
}

// AgentDetails is the AgentDetails schema.
type AgentDetails struct {
	OwnerActorID  string   `json:"owner_actor_id"`
	Description   *string  `json:"description"`
	AutonomyLevel string   `json:"autonomy_level"`
	GrantedScopes []string `json:"granted_scopes"`
	ModelHint     *string  `json:"model_hint"`
	Builtin       *string  `json:"builtin,omitempty"`
}

// FromAgent converts a store agent record.
func FromAgent(a store.AgentRecord) (Actor, AgentDetails) {
	scopes := a.GrantedScopes
	if scopes == nil {
		scopes = []string{}
	}
	return Actor{ID: a.ActorID, Kind: "agent", DisplayName: a.DisplayName},
		AgentDetails{OwnerActorID: a.OwnerActorID, Description: Nullable(a.Description), AutonomyLevel: a.AutonomyLevel, GrantedScopes: scopes, ModelHint: a.ModelHint, Builtin: a.Builtin}
}

// ActorRef is the ActorRef schema.
type ActorRef struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// EventSubject is the EventSubject schema.
type EventSubject struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	ProjectID string `json:"project_id,omitempty"`
	ItemID    string `json:"item_id,omitempty"`
}

// EventMutation names the client mutation that caused an event.
type EventMutation struct {
	Name             string `json:"name"`
	ClientMutationID string `json:"client_mutation_id"`
}

// Event is the Event schema.
type Event struct {
	Seq           int64           `json:"seq"`
	ID            string          `json:"id"`
	Type          string          `json:"type"`
	SchemaVersion int             `json:"schema_version"`
	WorkspaceID   string          `json:"workspace_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Actor         ActorRef        `json:"actor"`
	OnBehalfOf    *ActorRef       `json:"on_behalf_of,omitempty"`
	Subject       EventSubject    `json:"subject"`
	Mutation      *EventMutation  `json:"mutation,omitempty"`
	ImportID      string          `json:"import_id,omitempty"`
	AutomationID  string          `json:"automation_id,omitempty"`
	Imported      bool            `json:"imported,omitempty"`
	ErasedAt      *time.Time      `json:"erased_at,omitempty"`
	Payload       json.RawMessage `json:"payload"`
}

// FromEvent converts a stored event of a workspace.
func FromEvent(workspaceID string, e store.Event) Event {
	out := Event{Seq: e.Seq, ID: e.ID, Type: e.Type, SchemaVersion: e.SchemaVersion, WorkspaceID: workspaceID, OccurredAt: e.OccurredAt.UTC(),
		Actor: ActorRef{ID: e.ActorID, Kind: e.ActorKind}, Subject: EventSubject{Kind: e.Subject.Kind, ID: e.Subject.ID, ProjectID: e.Subject.ProjectID, ItemID: e.SubjectItemID}, ImportID: e.ImportID, AutomationID: e.AutomationID, ErasedAt: utcPtr(e.ErasedAt), Payload: e.Payload}
	if e.OnBehalfOfID != "" && e.OnBehalfOfID != e.ActorID {
		out.OnBehalfOf = &ActorRef{ID: e.OnBehalfOfID, Kind: e.OnBehalfKind}
	}
	if e.Mutation != nil {
		out.Mutation = &EventMutation{Name: e.Mutation.Name, ClientMutationID: e.Mutation.ClientMutationID}
	}
	return out
}

// utcPtr returns t in UTC, so every time on the wire ends in Z
// (specs/api-conventions.md).
func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// Notification is the Notification schema.
type Notification struct {
	ID        string     `json:"id"`
	Reason    string     `json:"reason"`
	Event     Event      `json:"event"`
	ItemID    *string    `json:"item_id"`
	CreatedAt time.Time  `json:"created_at"`
	ReadAt    *time.Time `json:"read_at"`
}

// FromNotification converts a stored notification and its event.
func FromNotification(workspaceID string, n store.Notification) Notification {
	out := Notification{ID: n.ID, Reason: n.Reason, Event: FromEvent(workspaceID, n.Event), CreatedAt: n.CreatedAt.UTC(), ReadAt: utcPtr(n.ReadAt)}
	if n.ItemID != "" {
		out.ItemID = &n.ItemID
	}
	return out
}

// Team is the Team schema.
type Team struct {
	ID            string `json:"id"`
	Key           string `json:"key"`
	Name          string `json:"name"`
	DescriptionMD string `json:"description_md"`
	ColorToken    string `json:"color_token"`
	// Icon is one emoji, or null for the default icon.
	Icon           *string   `json:"icon"`
	MemberActorIDs []string  `json:"member_actor_ids"`
	Version        int64     `json:"version"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// FromTeam converts a store team.
func FromTeam(t store.Team) Team {
	members := t.MemberActorIDs
	if members == nil {
		members = []string{}
	}
	return Team{ID: t.ID, Key: t.Key, Name: t.Name, DescriptionMD: t.DescriptionMD, ColorToken: t.ColorToken, Icon: Nullable(t.Icon),
		MemberActorIDs: members, Version: t.Version, CreatedAt: t.CreatedAt.UTC(), UpdatedAt: t.UpdatedAt.UTC()}
}

// ViewScope is the scope of a View.
type ViewScope struct {
	Kind string  `json:"kind"`
	ID   *string `json:"id"`
}

// ViewOrder is the order_by of a View.
type ViewOrder struct {
	Field     string `json:"field"`
	Direction string `json:"direction"`
}

// View is the View schema.
type View struct {
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	Scope        ViewScope       `json:"scope"`
	OwnerActorID string          `json:"owner_actor_id"`
	Shared       bool            `json:"shared"`
	Layout       string          `json:"layout"`
	Filter       json.RawMessage `json:"filter"`
	GroupBy      *string         `json:"group_by"`
	SubGroupBy   *string         `json:"sub_group_by"`
	OrderBy      ViewOrder       `json:"order_by"`
	Properties   []string        `json:"properties"`
	Version      int64           `json:"version"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// Order returns the wire form of an order.
func Order(field string, desc bool) ViewOrder {
	if desc {
		return ViewOrder{Field: field, Direction: "desc"}
	}
	return ViewOrder{Field: field, Direction: "asc"}
}

// FromView converts a store view.
func FromView(w store.View) View {
	props := w.Properties
	if props == nil {
		props = []string{}
	}
	return View{ID: w.ID, Name: w.Name, Description: w.Description, Scope: ViewScope{Kind: w.ScopeKind, ID: Nullable(w.ScopeID)}, OwnerActorID: w.OwnerActorID,
		Shared: w.Shared, Layout: w.Layout, Filter: w.Filter, GroupBy: Nullable(w.GroupBy), SubGroupBy: Nullable(w.SubGroupBy),
		OrderBy: Order(w.OrderField, w.OrderDesc), Properties: props, Version: w.Version, CreatedAt: w.CreatedAt.UTC(), UpdatedAt: w.UpdatedAt.UTC()}
}

// Field is the Field schema.
type Field struct {
	ID         string              `json:"id"`
	ProjectID  *string             `json:"project_id"`
	Key        string              `json:"key"`
	Name       string              `json:"name"`
	Type       string              `json:"type"`
	Options    []store.FieldOption `json:"options"`
	Position   int                 `json:"position"`
	ArchivedAt *time.Time          `json:"archived_at"`
	Version    int64               `json:"version"`
}

// FromField converts a store field.
func FromField(f store.Field) Field {
	options := f.Options
	if options == nil {
		options = []store.FieldOption{}
	}
	var archived *time.Time
	if f.ArchivedAt != nil {
		t := f.ArchivedAt.UTC()
		archived = &t
	}
	return Field{ID: f.ID, ProjectID: f.ProjectID, Key: f.Key, Name: f.Name, Type: f.Type, Options: options,
		Position: f.Position, ArchivedAt: archived, Version: f.Version}
}

// Automation is an automation as the API returns it
// (specs/automations.md).
type Automation struct {
	ID             string                   `json:"id"`
	ProjectID      *string                  `json:"project_id"`
	Name           string                   `json:"name"`
	Enabled        bool                     `json:"enabled"`
	Trigger        store.AutomationTrigger  `json:"trigger"`
	Actions        json.RawMessage          `json:"actions"`
	RunAsActorID   string                   `json:"run_as_actor_id"`
	DisabledReason *string                  `json:"disabled_reason"`
	LastFailure    *store.AutomationFailure `json:"last_failure"`
	Version        int64                    `json:"version"`
	CreatedAt      time.Time                `json:"created_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
}

// FromAutomation converts a store automation.
func FromAutomation(a store.Automation) Automation {
	failure := a.LastFailure
	if failure != nil {
		f := *failure
		f.At = f.At.UTC()
		failure = &f
	}
	return Automation{ID: a.ID, ProjectID: a.ProjectID, Name: a.Name, Enabled: a.Enabled, Trigger: a.Trigger, Actions: a.Actions,
		RunAsActorID: a.RunAsActorID, DisabledReason: a.DisabledReason, LastFailure: failure, Version: a.Version,
		CreatedAt: a.CreatedAt.UTC(), UpdatedAt: a.UpdatedAt.UTC()}
}

// ItemTemplate is the ItemTemplate schema.
type ItemTemplate struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Title     string `json:"title"`
	BodyMD    string `json:"body_md"`
	Priority  int    `json:"priority"`
	Estimate  *int   `json:"estimate"`
	// StatusID is the status new items start in; null for the project's
	// default.
	StatusID *string `json:"status_id"`
	// AssigneeActorID is who new items are assigned to; null for nobody.
	AssigneeActorID *string   `json:"assignee_actor_id"`
	LabelIDs        []string  `json:"label_ids"`
	Version         int64     `json:"version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// FromItemTemplate converts a store item template.
func FromItemTemplate(t store.ItemTemplate) ItemTemplate {
	labels := t.LabelIDs
	if labels == nil {
		labels = []string{}
	}
	return ItemTemplate{ID: t.ID, ProjectID: t.ProjectID, Name: t.Name, Title: t.Title, BodyMD: t.BodyMD, Priority: t.Priority,
		Estimate: t.Estimate, StatusID: t.StatusID, AssigneeActorID: t.AssigneeActorID, LabelIDs: labels, Version: t.Version, CreatedAt: t.CreatedAt.UTC(), UpdatedAt: t.UpdatedAt.UTC()}
}

// Intake is the Intake schema.
type Intake struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	Kind            string    `json:"kind"`
	Name            string    `json:"name"`
	Key             string    `json:"key"`
	DescriptionMD   string    `json:"description_md"`
	Accepting       bool      `json:"accepting"`
	HandlerActorIDs []string  `json:"handler_actor_ids"`
	ReplyName       string    `json:"reply_name"`
	RetentionDays   int       `json:"retention_days"`
	Version         int64     `json:"version"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// FromIntake converts a store intake.
func FromIntake(n store.Intake) Intake {
	handlers := n.HandlerActorIDs
	if handlers == nil {
		handlers = []string{}
	}
	return Intake{ID: n.ID, ProjectID: n.ProjectID, Kind: n.Kind, Name: n.Name, Key: n.Key, DescriptionMD: n.DescriptionMD, Accepting: n.Accepting,
		HandlerActorIDs: handlers, ReplyName: n.ReplyName, RetentionDays: n.RetentionDays, Version: n.Version, CreatedAt: n.CreatedAt.UTC(), UpdatedAt: n.UpdatedAt.UTC()}
}

// Initiative is the Initiative schema.
type Initiative struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	DescriptionMD string    `json:"description_md"`
	Status        string    `json:"status"`
	LeadActorID   *string   `json:"lead_actor_id"`
	TargetOn      *string   `json:"target_on"`
	ProjectIDs    []string  `json:"project_ids"`
	Version       int64     `json:"version"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// FromInitiative converts a store initiative.
func FromInitiative(in store.Initiative) Initiative {
	ids := in.ProjectIDs
	if ids == nil {
		ids = []string{}
	}
	return Initiative{ID: in.ID, Name: in.Name, DescriptionMD: in.DescriptionMD, Status: in.Status, LeadActorID: in.LeadActorID,
		TargetOn: DatePtr(in.TargetOn), ProjectIDs: ids, Version: in.Version, CreatedAt: in.CreatedAt.UTC(), UpdatedAt: in.UpdatedAt.UTC()}
}

// Contact is the Contact schema.
type Contact struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Email       string `json:"email"`
	Locale      string `json:"locale"`
	Trusted     bool   `json:"trusted"`
	Blocked     bool   `json:"blocked"`
}

// Request is the Request schema.
type Request struct {
	ID              string     `json:"id"`
	Number          int64      `json:"number"`
	Ref             string     `json:"ref"`
	IntakeID        string     `json:"intake_id"`
	ProjectID       string     `json:"project_id"`
	Subject         string     `json:"subject"`
	Contact         Contact    `json:"contact"`
	Channel         string     `json:"channel"`
	State           string     `json:"state"`
	AssigneeActorID *string    `json:"assignee_actor_id"`
	ItemIDs         []string   `json:"item_ids"`
	ReceivedAt      time.Time  `json:"received_at"`
	LastMessageAt   time.Time  `json:"last_message_at"`
	ClosedAt        *time.Time `json:"closed_at"`
	Version         int64      `json:"version"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// FromRequest converts a store request.
func FromRequest(r store.Request) Request {
	var closed *time.Time
	if r.ClosedAt != nil {
		c := r.ClosedAt.UTC()
		closed = &c
	}
	itemIDs := r.ItemIDs
	if itemIDs == nil {
		itemIDs = []string{}
	}
	return Request{ID: r.ID, Number: r.Number, Ref: "R-" + strconv.FormatInt(r.Number, 10), IntakeID: r.IntakeID, ProjectID: r.ProjectID,
		Subject: r.Subject, Contact: Contact{ID: r.Contact.ActorID, DisplayName: r.Contact.DisplayName, Email: r.Contact.Email, Locale: r.Contact.Locale, Trusted: r.Contact.Trusted, Blocked: r.Contact.Blocked},
		Channel: r.Channel, State: r.State, AssigneeActorID: Nullable(r.AssigneeActorID), ItemIDs: itemIDs, ReceivedAt: r.ReceivedAt.UTC(),
		LastMessageAt: r.LastMessageAt.UTC(), ClosedAt: closed, Version: r.Version, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}
}

// RequestMessage is the RequestMessage schema.
type RequestMessage struct {
	ID            string    `json:"id"`
	RequestID     string    `json:"request_id"`
	Direction     string    `json:"direction"`
	AuthorActorID string    `json:"author_actor_id"`
	BodyMD        string    `json:"body_md"`
	CreatedAt     time.Time `json:"created_at"`
}

// FromRequestMessage converts a store request message.
func FromRequestMessage(m store.RequestMessage) RequestMessage {
	return RequestMessage{ID: m.ID, RequestID: m.RequestID, Direction: m.Direction, AuthorActorID: m.AuthorActorID, BodyMD: m.BodyMD, CreatedAt: m.CreatedAt.UTC()}
}

// RequestNote is the RequestNote schema.
type RequestNote struct {
	ID            string    `json:"id"`
	RequestID     string    `json:"request_id"`
	AuthorActorID string    `json:"author_actor_id"`
	BodyMD        string    `json:"body_md"`
	CreatedAt     time.Time `json:"created_at"`
}

// FromRequestNote converts a store request note.
func FromRequestNote(n store.RequestNote) RequestNote {
	return RequestNote{ID: n.ID, RequestID: n.RequestID, AuthorActorID: n.AuthorActorID, BodyMD: n.BodyMD, CreatedAt: n.CreatedAt.UTC()}
}

// HeldSubmission is the HeldSubmission schema.
type HeldSubmission struct {
	ID         string     `json:"id"`
	RequestID  string     `json:"request_id"`
	IntakeID   string     `json:"intake_id"`
	NewRequest bool       `json:"new_request"`
	Contact    HeldSender `json:"contact"`
	Subject    string     `json:"subject"`
	BodyMD     string     `json:"body_md"`
	Channel    string     `json:"channel"`
	Reason     string     `json:"reason"`
	ReceivedAt time.Time  `json:"received_at"`
	ExpiresAt  *time.Time `json:"expires_at"`
}

// HeldSender is who sent a held submission.
type HeldSender struct {
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
	Locale      string `json:"locale"`
}

// FromHeldSubmission converts a store held submission.
func FromHeldSubmission(h store.HeldSubmission) HeldSubmission {
	var expires *time.Time
	if h.ExpiresAt != nil {
		e := h.ExpiresAt.UTC()
		expires = &e
	}
	return HeldSubmission{ID: h.ID, RequestID: h.RequestID, IntakeID: h.IntakeID, NewRequest: h.NewRequest,
		Contact: HeldSender{Email: h.Email, DisplayName: h.DisplayName, Locale: h.Locale}, Subject: h.Subject, BodyMD: h.BodyMD,
		Channel: h.Channel, Reason: h.Reason, ReceivedAt: h.ReceivedAt.UTC(), ExpiresAt: expires}
}
