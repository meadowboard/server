// Package export builds export documents (specs/export.md).
package export

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// Format and FormatVersion name the document format.
const (
	Format        = "meadowboard.export"
	FormatVersion = 1
)

// Source names where a document came from.
type Source struct {
	WorkspaceID   string `json:"workspace_id"`
	ServerVersion string `json:"server_version,omitempty"`
}

// ProjectMember is a project membership in a document.
type ProjectMember struct {
	ProjectID string `json:"project_id"`
	ActorID   string `json:"actor_id"`
}

// ItemAccess is an explicit grant of access to an item in a document.
type ItemAccess struct {
	ItemID  string `json:"item_id"`
	ActorID string `json:"actor_id"`
}

// Actor is an actor a document refers to.
type Actor struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
	Status      string `json:"status"`
}

// Document is the ExportDocument schema.
type Document struct {
	Format         string               `json:"format"`
	FormatVersion  int                  `json:"format_version"`
	ExportedAt     time.Time            `json:"exported_at"`
	Seq            int64                `json:"seq"`
	Source         Source               `json:"source"`
	Projects       []wire.Project       `json:"projects"`
	Statuses       []wire.Status        `json:"statuses"`
	Labels         []wire.Label         `json:"labels"`
	Cycles         []wire.Cycle         `json:"cycles"`
	Releases       []wire.Release       `json:"releases"`
	Teams          []wire.Team          `json:"teams"`
	Items          []wire.Item          `json:"items"`
	ItemLinks      []wire.ItemLink      `json:"item_links"`
	Comments       []wire.Comment       `json:"comments"`
	Attachments    []wire.Attachment    `json:"attachments"`
	ProjectMembers []ProjectMember      `json:"project_members"`
	ItemAccess     []ItemAccess         `json:"item_access"`
	Proposals      []wire.Proposal      `json:"proposals"`
	ProjectUpdates []wire.ProjectUpdate `json:"project_updates"`
	ItemTemplates  []wire.ItemTemplate  `json:"item_templates"`
	Initiatives    []wire.Initiative    `json:"initiatives"`
	Documents      []wire.Document      `json:"documents"`
	Worklogs       []wire.Worklog       `json:"worklogs"`
	ProjectLinks   []wire.ProjectLink   `json:"project_links"`
	Actors         []Actor              `json:"actors"`
	Events         *[]wire.Event        `json:"events,omitempty"`
}

func mapSorted[T, U any](in []T, f func(T) U, key func(U) string) []U {
	out := make([]U, 0, len(in))
	for _, v := range in {
		out = append(out, f(v))
	}
	slices.SortFunc(out, func(a, b U) int { return cmp.Compare(key(a), key(b)) })
	return out
}

// New builds the document from what an export read. Arrays are sorted by
// id (links by their ends and kind, memberships and grants by their ids).
func New(workspaceID, serverVersion string, d store.ExportData, includeEvents bool, at time.Time) Document {
	doc := Document{Format: Format, FormatVersion: FormatVersion, ExportedAt: at.UTC(), Seq: d.Seq,
		Source:         Source{WorkspaceID: workspaceID, ServerVersion: serverVersion},
		Projects:       mapSorted(d.Projects, wire.FromProject, func(p wire.Project) string { return p.ID }),
		Statuses:       mapSorted(d.Statuses, wire.FromStatus, func(s wire.Status) string { return s.ID }),
		Labels:         mapSorted(d.Labels, wire.FromLabel, func(l wire.Label) string { return l.ID }),
		Cycles:         mapSorted(d.Cycles, wire.FromCycle, func(c wire.Cycle) string { return c.ID }),
		Releases:       mapSorted(d.Releases, wire.FromRelease, func(r wire.Release) string { return r.ID }),
		Teams:          mapSorted(d.Teams, wire.FromTeam, func(t wire.Team) string { return t.ID }),
		Items:          mapSorted(d.Items, wire.FromItem, func(it wire.Item) string { return it.ID }),
		Comments:       mapSorted(d.Comments, wire.FromComment, func(c wire.Comment) string { return c.ID }),
		Attachments:    mapSorted(d.Attachments, wire.FromAttachment, func(a wire.Attachment) string { return a.ID }),
		Proposals:      mapSorted(d.Proposals, wire.FromProposal, func(p wire.Proposal) string { return p.ID }),
		ProjectUpdates: mapSorted(d.ProjectUpdates, wire.FromProjectUpdate, func(u wire.ProjectUpdate) string { return u.ID }),
		ItemTemplates:  mapSorted(d.ItemTemplates, wire.FromItemTemplate, func(t wire.ItemTemplate) string { return t.ID }),
		Initiatives:    mapSorted(d.Initiatives, wire.FromInitiative, func(in wire.Initiative) string { return in.ID }),
		Documents:      mapSorted(d.Documents, wire.FromDocument, func(d wire.Document) string { return d.ID }),
		Worklogs:       mapSorted(d.Worklogs, wire.FromWorklog, func(w wire.Worklog) string { return w.ID }),
		ProjectLinks:   mapSorted(d.ProjectLinks, wire.FromProjectLink, func(l wire.ProjectLink) string { return l.ID }),
		ItemLinks: mapSorted(d.ItemLinks, func(l store.ItemLink) wire.ItemLink { return wire.ItemLink(l) },
			func(l wire.ItemLink) string { return l.FromItemID + l.ToItemID + l.Kind }),
		ProjectMembers: mapSorted(d.ProjectMembers, func(m store.ProjectMember) ProjectMember { return ProjectMember(m) },
			func(m ProjectMember) string { return m.ProjectID + m.ActorID }),
		ItemAccess: mapSorted(d.ItemAccess, func(g store.ItemAccessGrant) ItemAccess { return ItemAccess(g) },
			func(g ItemAccess) string { return g.ItemID + g.ActorID }),
		Actors: mapSorted(d.Actors, func(a store.Actor) Actor {
			return Actor{ID: a.ID, Kind: a.Kind, DisplayName: a.DisplayName, Status: a.Status}
		},
			func(a Actor) string { return a.ID }),
	}
	if includeEvents {
		events := make([]wire.Event, 0, len(d.Events))
		for _, e := range d.Events {
			events = append(events, wire.FromEvent(workspaceID, e))
		}
		doc.Events = &events
	}
	return doc
}

// Counts returns the number of entities of each kind in the document.
func (d Document) Counts() map[string]int {
	c := map[string]int{"projects": len(d.Projects), "statuses": len(d.Statuses), "labels": len(d.Labels), "cycles": len(d.Cycles), "releases": len(d.Releases), "teams": len(d.Teams),
		"items": len(d.Items), "item_links": len(d.ItemLinks), "comments": len(d.Comments), "attachments": len(d.Attachments),
		"project_members": len(d.ProjectMembers), "item_access": len(d.ItemAccess), "proposals": len(d.Proposals), "project_updates": len(d.ProjectUpdates), "item_templates": len(d.ItemTemplates), "initiatives": len(d.Initiatives), "documents": len(d.Documents), "worklogs": len(d.Worklogs), "project_links": len(d.ProjectLinks), "actors": len(d.Actors)}
	if d.Events != nil {
		c["events"] = len(*d.Events)
	}
	return c
}

// Encode writes the document as JSON with sorted keys, so two exports of
// the same data are byte-identical apart from exported_at, seq and source.
func (d Document) Encode() ([]byte, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	// encoding/json writes map keys sorted.
	return json.Marshal(tree)
}

// Gzip compresses an encoded document.
func Gzip(doc []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(doc); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Build reads and encodes the export of a job, compressed.
func Build(ctx context.Context, db *store.DB, workspaceID, serverVersion string, job store.ExportJob, now time.Time) ([]byte, Document, error) {
	data, err := db.ReadExport(ctx, job.Viewer(now), job.Projects, job.IncludeEvents)
	if err != nil {
		return nil, Document{}, err
	}
	doc := New(workspaceID, serverVersion, data, job.IncludeEvents, now)
	raw, err := doc.Encode()
	if err != nil {
		return nil, Document{}, err
	}
	gz, err := Gzip(raw)
	return gz, doc, err
}
