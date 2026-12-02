package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/store"
)

type projectJSON struct {
	ID         string     `json:"id"`
	Key        string     `json:"key"`
	Name       string     `json:"name"`
	Visibility string     `json:"visibility"`
	ArchivedAt *time.Time `json:"archived_at"`
	Version    int64      `json:"version"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

func toProjectJSON(p store.Project) projectJSON {
	return projectJSON{ID: p.ID, Key: p.Key, Name: p.Name, Visibility: p.Visibility, ArchivedAt: p.ArchivedAt, Version: p.Version, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt}
}

type statusJSON struct {
	ID        string  `json:"id"`
	ProjectID string  `json:"project_id"`
	NameKey   *string `json:"name_key"`
	Name      *string `json:"name"`
	Category  string  `json:"category"`
	Position  int     `json:"position"`
	Version   int64   `json:"version"`
}

type labelJSON struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Color     string `json:"color"`
	Version   int64  `json:"version"`
}

type cycleJSON struct {
	ID        string `json:"id"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	StartsOn  string `json:"starts_on"`
	EndsOn    string `json:"ends_on"`
	Version   int64  `json:"version"`
}

type projectListJSON struct {
	Projects   []projectJSON `json:"projects"`
	NextCursor *string       `json:"next_cursor"`
}

type projectDetailJSON struct {
	Project  projectJSON  `json:"project"`
	Statuses []statusJSON `json:"statuses"`
	Labels   []labelJSON  `json:"labels"`
	Cycles   []cycleJSON  `json:"cycles"`
}

type projectCursor struct {
	Key string `json:"k"`
}

func (a *API) listProjects(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "projects:read")
	if !ok {
		return
	}
	var after projectCursor
	limit, _, err := paging(r, &after)
	if err != nil {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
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
	ws, _ := WorkspaceFrom(r.Context())
	projects, err := ws.DB.ListProjects(r.Context(), p.Viewer(a.opts.Clock.Now()), after.Key, archived, limit+1)
	if err != nil {
		a.internalError(w, r, "list projects", err)
		return
	}
	out := projectListJSON{Projects: []projectJSON{}}
	if len(projects) > limit {
		projects = projects[:limit]
		out.NextCursor = encodeCursor(projectCursor{Key: projects[limit-1].Key})
	}
	for _, pr := range projects {
		out.Projects = append(out.Projects, toProjectJSON(pr))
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
	out := projectDetailJSON{Project: toProjectJSON(project), Statuses: []statusJSON{}, Labels: []labelJSON{}, Cycles: []cycleJSON{}}
	for _, s := range wf.Statuses {
		out.Statuses = append(out.Statuses, statusJSON{ID: s.ID, ProjectID: s.ProjectID, NameKey: s.NameKey, Name: s.Name, Category: s.Category, Position: s.Position, Version: s.Version})
	}
	for _, l := range wf.Labels {
		out.Labels = append(out.Labels, labelJSON{ID: l.ID, ProjectID: l.ProjectID, Name: l.Name, Color: l.ColorToken, Version: l.Version})
	}
	for _, c := range wf.Cycles {
		out.Cycles = append(out.Cycles, cycleJSON{ID: c.ID, ProjectID: c.ProjectID, Name: c.Name, StartsOn: c.StartsOn.Format(time.DateOnly), EndsOn: c.EndsOn.Format(time.DateOnly), Version: c.Version})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) internalError(w http.ResponseWriter, r *http.Request, msg string, err error) {
	a.opts.Log.ErrorContext(r.Context(), msg, "err", err)
	writeProblem(w, r, a.opts.Messages, http.StatusInternalServerError, "problem.internal")
}
