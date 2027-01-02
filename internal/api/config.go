package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/meadowboard/server/internal/spec"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// configProjectJSON is a project with its workflow and members in
// WorkspaceConfig.
type configProjectJSON struct {
	Project        wire.Project        `json:"project"`
	Statuses       []wire.Status       `json:"statuses"`
	Labels         []wire.Label        `json:"labels"`
	Cycles         []wire.Cycle        `json:"cycles"`
	Releases       []wire.Release      `json:"releases"`
	ItemTemplates  []wire.ItemTemplate `json:"item_templates"`
	Intakes        []wire.Intake       `json:"intakes"`
	MemberActorIDs []string            `json:"member_actor_ids"`
}

// configAppJSON is an installed app in WorkspaceConfig, without secrets.
type configAppJSON struct {
	ID            string               `json:"id"`
	ManifestID    string               `json:"manifest_id"`
	Name          string               `json:"name"`
	Version       string               `json:"version"`
	GrantedScopes []string             `json:"granted_scopes"`
	CustomFields  []appCustomFieldJSON `json:"custom_fields"`
}

// workspaceConfigJSON is the WorkspaceConfig schema.
type workspaceConfigJSON struct {
	ConfigVersion int64               `json:"config_version"`
	Settings      wire.Settings       `json:"settings"`
	Projects      []configProjectJSON `json:"projects"`
	Teams         []wire.Team         `json:"teams"`
	Views         []wire.View         `json:"views"`
	Fields        []wire.Field        `json:"fields"`
	Automations   []wire.Automation   `json:"automations"`
	Initiatives   []wire.Initiative   `json:"initiatives"`
	Apps          []configAppJSON     `json:"apps"`
}

// configPage is how many rows each list read takes at a time.
const configPage = 200

// getConfig is GET /v1/config (specs/config.md).
func (a *API) getConfig(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	ctx := r.Context()
	ws, _ := WorkspaceFrom(ctx)
	v := p.Viewer(a.opts.Clock.Now())
	out := workspaceConfigJSON{Projects: []configProjectJSON{}, Teams: []wire.Team{}, Views: []wire.View{}, Fields: []wire.Field{}, Automations: []wire.Automation{}, Initiatives: []wire.Initiative{}, Apps: []configAppJSON{}}
	// Read first: a change made while the rest is read shows up in the
	// document with an older version, never the other way round.
	version, err := ws.DB.ConfigVersion(ctx)
	if err != nil {
		a.internalError(w, r, "config: version", err)
		return
	}
	out.ConfigVersion = version
	settings, err := ws.DB.Settings(ctx)
	if err != nil {
		a.internalError(w, r, "config: settings", err)
		return
	}
	out.Settings = wire.FromSettings(settings)
	intakes, err := ws.DB.ListIntakes(ctx, v)
	if err != nil {
		a.internalError(w, r, "config: intakes", err)
		return
	}

	for after := ""; ; {
		projects, err := ws.DB.ListProjects(ctx, v, after, true, "", "", configPage)
		if err != nil {
			a.internalError(w, r, "config: list projects", err)
			return
		}
		for _, pr := range projects {
			wf, err := ws.DB.GetProjectWorkflow(ctx, v, pr.ID)
			if err != nil {
				a.internalError(w, r, "config: project workflow", err)
				return
			}
			members, err := a.configMembers(r, ws.DB, v, pr.ID)
			if err != nil {
				a.internalError(w, r, "config: project members", err)
				return
			}
			cp := configProjectJSON{Project: wire.FromProject(pr), Statuses: []wire.Status{}, Labels: []wire.Label{},
				Cycles: []wire.Cycle{}, Releases: []wire.Release{}, ItemTemplates: []wire.ItemTemplate{}, Intakes: []wire.Intake{}, MemberActorIDs: members}
			for _, s := range wf.Statuses {
				cp.Statuses = append(cp.Statuses, wire.FromStatus(s))
			}
			for _, l := range wf.Labels {
				cp.Labels = append(cp.Labels, wire.FromLabel(l))
			}
			for _, c := range wf.Cycles {
				cp.Cycles = append(cp.Cycles, wire.FromCycle(c))
			}
			for _, rel := range wf.Releases {
				cp.Releases = append(cp.Releases, wire.FromRelease(rel))
			}
			templates, err := ws.DB.ListItemTemplates(ctx, v, pr.ID)
			if err != nil {
				a.internalError(w, r, "config: item templates", err)
				return
			}
			for _, t := range templates {
				cp.ItemTemplates = append(cp.ItemTemplates, wire.FromItemTemplate(t))
			}
			for _, n := range intakes {
				if n.ProjectID == pr.ID {
					cp.Intakes = append(cp.Intakes, wire.FromIntake(n))
				}
			}
			out.Projects = append(out.Projects, cp)
		}
		if len(projects) < configPage {
			break
		}
		after = projects[len(projects)-1].Key
	}

	for after := ""; ; {
		teams, err := ws.DB.ListTeams(ctx, v, after, configPage)
		if err != nil {
			a.internalError(w, r, "config: list teams", err)
			return
		}
		for _, t := range teams {
			out.Teams = append(out.Teams, wire.FromTeam(t))
		}
		if len(teams) < configPage {
			break
		}
		after = teams[len(teams)-1].Key
	}

	for after := ""; ; {
		views, err := ws.DB.ListViews(ctx, v, store.ViewFilter{}, after, configPage)
		if err != nil {
			a.internalError(w, r, "config: list views", err)
			return
		}
		for _, view := range views {
			if view.Shared {
				out.Views = append(out.Views, wire.FromView(view))
			}
		}
		if len(views) < configPage {
			break
		}
		after = views[len(views)-1].ID
	}

	fields, err := ws.DB.ListFields(ctx, v)
	if err != nil {
		a.internalError(w, r, "config: list fields", err)
		return
	}
	for _, f := range fields {
		out.Fields = append(out.Fields, wire.FromField(f))
	}

	automations, err := ws.DB.ListAutomations(ctx, v)
	if err != nil {
		a.internalError(w, r, "config: list automations", err)
		return
	}
	for _, au := range automations {
		out.Automations = append(out.Automations, wire.FromAutomation(au))
	}

	initiatives, err := ws.DB.ListInitiatives(ctx, v)
	if err != nil {
		a.internalError(w, r, "config: list initiatives", err)
		return
	}
	for _, in := range initiatives {
		out.Initiatives = append(out.Initiatives, wire.FromInitiative(in))
	}

	apps, err := ws.DB.ListInstalledApps(ctx)
	if err != nil {
		a.internalError(w, r, "config: list apps", err)
		return
	}
	for _, rec := range apps {
		app := fromAppRecord(rec, r.Header.Get("Accept-Language"))
		out.Apps = append(out.Apps, configAppJSON{ID: app.ID, ManifestID: app.ManifestID, Name: app.Name, Version: app.Version,
			GrantedScopes: app.GrantedScopes, CustomFields: app.CustomFields})
	}
	writeJSON(w, http.StatusOK, out)
}

// configMembers returns the ids of a project's explicit members.
func (a *API) configMembers(r *http.Request, db *store.DB, v store.Viewer, projectID string) ([]string, error) {
	ids := []string{}
	var after *store.ActorCursor
	for {
		actors, err := db.ListActors(r.Context(), v, store.ActorFilter{ProjectID: projectID, IncludeDisabled: true}, after, configPage)
		if err != nil {
			return nil, err
		}
		for _, actor := range actors {
			ids = append(ids, actor.ID)
		}
		if len(actors) < configPage {
			break
		}
		last := actors[len(actors)-1]
		after = &store.ActorCursor{DisplayName: last.DisplayName, ID: last.ID}
	}
	slices.Sort(ids)
	return ids, nil
}

// getConfigSchema is GET /v1/config/schema (specs/config.md, Schema).
func (a *API) getConfigSchema(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireScope(w, r, "projects:read"); !ok {
		return
	}
	doc, err := spec.ConfigSchema()
	if err != nil {
		a.internalError(w, r, "config schema", err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(doc))
}
