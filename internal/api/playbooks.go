package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"

	"github.com/meadowboard/server/internal/playbook"
	"github.com/meadowboard/server/internal/spec"
)

// playbooks are the embedded setup playbooks, loaded once.
var playbooks = sync.OnceValues(func() ([]playbook.Playbook, error) {
	cat, err := spec.Mutations()
	if err != nil {
		return nil, err
	}
	return playbook.Load(cat.ValidatePlaybook)
})

type playbookOptionJSON struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type playbookQuestionJSON struct {
	ID       string               `json:"id"`
	Type     string               `json:"type"`
	Label    string               `json:"label"`
	Help     string               `json:"help,omitempty"`
	Required bool                 `json:"required"`
	Default  json.RawMessage      `json:"default,omitempty"`
	Pattern  string               `json:"pattern,omitempty"`
	Options  []playbookOptionJSON `json:"options,omitempty"`
}

// playbookSummaryJSON is the PlaybookSummary schema.
type playbookSummaryJSON struct {
	ID              string                 `json:"id"`
	Version         string                 `json:"version"`
	Name            string                 `json:"name"`
	Description     string                 `json:"description"`
	Questions       []playbookQuestionJSON `json:"questions"`
	RecommendedApps []string               `json:"recommended_apps"`
}

// listPlaybooks is GET /v1/playbooks (specs/playbooks.md).
func (a *API) listPlaybooks(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireScope(w, r, "projects:read"); !ok {
		return
	}
	all, err := playbooks()
	if err != nil {
		a.internalError(w, r, "playbooks", err)
		return
	}
	lang := r.Header.Get("Accept-Language")
	msg := func(key string) string { return a.opts.Messages.Message(lang, key) }
	out := struct {
		Playbooks []playbookSummaryJSON `json:"playbooks"`
	}{Playbooks: []playbookSummaryJSON{}}
	for _, p := range all {
		s := playbookSummaryJSON{ID: p.ID, Version: p.Version, Name: msg(p.NameKey), Description: msg(p.DescriptionKey),
			Questions: []playbookQuestionJSON{}, RecommendedApps: p.RecommendedApps}
		if s.RecommendedApps == nil {
			s.RecommendedApps = []string{}
		}
		for _, q := range p.Questions {
			qj := playbookQuestionJSON{ID: q.ID, Type: q.Type, Label: msg(q.LabelKey), Required: q.Required, Default: q.Default, Pattern: q.Pattern}
			if q.HelpKey != "" {
				qj.Help = msg(q.HelpKey)
			}
			for _, o := range q.Options {
				qj.Options = append(qj.Options, playbookOptionJSON{ID: o.ID, Label: msg(o.LabelKey)})
			}
			s.Questions = append(s.Questions, qj)
		}
		out.Playbooks = append(out.Playbooks, s)
	}
	writeJSON(w, http.StatusOK, out)
}

// renderPlaybook is POST /v1/playbooks/{playbookId}/render
// (specs/playbooks.md, Rendering).
func (a *API) renderPlaybook(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireScope(w, r, "projects:read"); !ok {
		return
	}
	var body struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if !a.decodeJSONBody(w, r, &body, false) {
		return
	}
	if body.Answers == nil {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/answers")
		return
	}
	all, err := playbooks()
	if err != nil {
		a.internalError(w, r, "playbooks", err)
		return
	}
	id := r.PathValue("playbookId")
	var p *playbook.Playbook
	for i := range all {
		if all[i].ID == id {
			p = &all[i]
		}
	}
	if p == nil {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "playbook.not_found")
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	settings, err := ws.DB.Settings(r.Context())
	if err != nil {
		a.internalError(w, r, "playbook: settings", err)
		return
	}
	t := func(key string) string { return a.opts.Messages.Message(settings.DefaultLocale, key) }
	steps, err := p.Render(body.Answers, t)
	var invalid *playbook.AnswersError
	if errors.As(err, &invalid) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "playbook.answers_invalid", invalid.Pointer)
		return
	} else if err != nil {
		a.internalError(w, r, "playbook: render", err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		PlaybookID      string                  `json:"playbook_id"`
		PlaybookVersion string                  `json:"playbook_version"`
		Title           string                  `json:"title"`
		Steps           []playbook.RenderedStep `json:"steps"`
	}{p.ID, p.Version, t(p.NameKey), steps})
}
