package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// maxSearchWords bounds the work one search does.
const maxSearchWords = 16

type searchCursor struct {
	Score     int       `json:"s"`
	UpdatedAt time.Time `json:"u"`
	ID        string    `json:"i"`
}

// valid rejects forged positions: cursors are not signed.
func (c *searchCursor) valid() bool { return isUUID(c.ID) }

// searchItems is GET /v1/search/items: a word-prefix search, or with no q
// a filter, over every item the caller can see.
func (a *API) searchItems(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	var after searchCursor
	limit, hasCursor, err := paging(r, &after)
	q := r.URL.Query()
	s := store.ItemSearch{ProjectID: q.Get("project"), StatusCategory: q.Get("status_category"), AssigneeID: q.Get("assignee")}
	for _, id := range []string{s.ProjectID, s.AssigneeID} {
		if id != "" && !isUUID(id) {
			err = errBadPaging
		}
	}
	if s.StatusCategory != "" && !statusCategories[s.StatusCategory] {
		err = errBadPaging
	}
	text, hasText := q["q"]
	if hasText {
		if n := utf8.RuneCountInString(text[0]); n < 1 || n > 200 {
			err = errBadPaging
		}
		s.Words = searchWords(text[0])
		if m := itemRef.FindStringSubmatch(strings.TrimSpace(text[0])); m != nil {
			s.RefKey = m[1]
			s.RefNumber, _ = strconv.Atoi(m[2])
		}
		if len(s.Words) > maxSearchWords {
			err = errBadPaging
		}
	}
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	v := p.Viewer(a.opts.Clock.Now())
	if s.ProjectID != "" {
		if _, err := ws.DB.GetProject(r.Context(), v, s.ProjectID); errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
			return
		} else if err != nil {
			a.internalError(w, r, "get project", err)
			return
		}
	}
	out := itemListJSON{Items: []wire.Item{}}
	if hasText && len(s.Words) == 0 {
		writeJSON(w, http.StatusOK, out) // nothing to match, such as punctuation only
		return
	}
	var cursor *store.SearchCursor
	if hasCursor {
		cursor = &store.SearchCursor{Score: after.Score, UpdatedAt: after.UpdatedAt, ID: after.ID}
	}
	hits, err := ws.DB.SearchItems(r.Context(), v, s, cursor, limit+1)
	if err != nil {
		a.internalError(w, r, "search items", err)
		return
	}
	if len(hits) > limit {
		hits = hits[:limit]
		last := hits[limit-1]
		out.NextCursor = encodeCursor(r, searchCursor{Score: last.Score, UpdatedAt: last.UpdatedAt, ID: last.ID})
	}
	for _, h := range hits {
		out.Items = append(out.Items, wire.FromItem(h.Item))
	}
	writeJSON(w, http.StatusOK, out)
}

// searchWords splits search text into words of letters and digits, folded
// like the store folds item text: decomposed, without combining
// diacritical marks, in lower case. Repeated words are dropped.
func searchWords(text string) []string {
	folded := strings.Map(func(r rune) rune {
		if r >= 0x300 && r <= 0x36f {
			return -1
		}
		return r
	}, norm.NFD.String(text))
	folded = strings.ToLower(folded)
	var words []string
	for _, w := range strings.FieldsFunc(folded, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	return words
}
