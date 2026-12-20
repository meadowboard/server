package api

import (
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type projectListJSON struct {
	Projects      []wire.Project       `json:"projects"`
	LatestUpdates []wire.ProjectUpdate `json:"latest_updates"`
	NextCursor    *string              `json:"next_cursor"`
}

type projectDetailJSON struct {
	Project   wire.Project   `json:"project"`
	Statuses  []wire.Status  `json:"statuses"`
	Labels    []wire.Label   `json:"labels"`
	Cycles    []wire.Cycle   `json:"cycles"`
	Releases  []wire.Release `json:"releases"`
	Following *bool          `json:"following,omitempty"`
	// LatestUpdate is the project's newest update, or null when it has none.
	LatestUpdate *wire.ProjectUpdate `json:"latest_update"`
}

type projectCursor struct {
	Key string `json:"k"`
}

// valid rejects forged positions: cursors are not signed.
func (c *projectCursor) valid() bool { return validText(c.Key) }

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	var after projectCursor
	limit, _, err := paging(r, &after)
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	archived := false
	switch r.URL.Query().Get("archived") {
	case "", "false":
	case "true":
		archived = true
	default:
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	team := r.URL.Query().Get("team")
	if team != "" && !isUUID(team) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && !domain.IsProjectState(state) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	projects, err := ws.DB.ListProjects(r.Context(), p.Viewer(a.opts.Clock.Now()), after.Key, archived, team, state, limit+1)
	if err != nil {
		a.internalError(w, r, "list projects", err)
		return
	}
	out := projectListJSON{Projects: []wire.Project{}, LatestUpdates: []wire.ProjectUpdate{}}
	if len(projects) > limit {
		projects = projects[:limit]
		out.NextCursor = encodeCursor(r, projectCursor{Key: projects[limit-1].Key})
	}
	ids := make([]string, 0, len(projects))
	for _, pr := range projects {
		out.Projects = append(out.Projects, wire.FromProject(pr))
		ids = append(ids, pr.ID)
	}
	latest, err := ws.DB.LatestProjectUpdates(r.Context(), ids)
	if err != nil {
		a.internalError(w, r, "list projects", err)
		return
	}
	for _, u := range latest {
		out.LatestUpdates = append(out.LatestUpdates, wire.FromProjectUpdate(u))
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) getProject(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	id := r.PathValue("projectId")
	if !isUUID(id) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	project, err := ws.DB.GetProject(r.Context(), v, id)
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get project", err)
		return
	}
	wf, err := ws.DB.GetProjectWorkflow(r.Context(), v, id)
	if err != nil {
		a.internalError(w, r, "get project workflow", err)
		return
	}
	out := projectDetailJSON{Project: wire.FromProject(project), Statuses: []wire.Status{}, Labels: []wire.Label{}, Cycles: []wire.Cycle{}, Releases: []wire.Release{}}
	for _, s := range wf.Statuses {
		out.Statuses = append(out.Statuses, wire.FromStatus(s))
	}
	for _, l := range wf.Labels {
		out.Labels = append(out.Labels, wire.FromLabel(l))
	}
	for _, c := range wf.Cycles {
		out.Cycles = append(out.Cycles, wire.FromCycle(c))
	}
	for _, rel := range wf.Releases {
		out.Releases = append(out.Releases, wire.FromRelease(rel))
	}
	updates, err := ws.DB.ListProjectUpdates(r.Context(), v, id, nil, 1)
	if err != nil {
		a.internalError(w, r, "read latest project update", err)
		return
	}
	if len(updates) > 0 {
		u := wire.FromProjectUpdate(updates[0])
		out.LatestUpdate = &u
	}
	if p.Actor.Kind == "human" {
		following, err := ws.DB.IsFollowingProject(r.Context(), id, p.Actor.ID)
		if err != nil {
			a.internalError(w, r, "read project follow", err)
			return
		}
		out.Following = &following
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) internalError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	a.opts.Log.ErrorContext(r.Context(), msg, "err", err)
	writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
}
