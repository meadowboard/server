package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/domain/filter"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

type itemQueryJSON struct {
	Filter  json.RawMessage `json:"filter"`
	OrderBy *struct {
		Field     string `json:"field"`
		Direction string `json:"direction"`
	} `json:"order_by"`
	Today           *string `json:"today"`
	IncludeArchived bool    `json:"include_archived"`
}

// queryCursor is a position in the results of one query body; Hash ties
// it to that body, since the body is not part of the URL.
type queryCursor struct {
	Value *string `json:"v"`
	ID    string  `json:"id"`
	Hash  string  `json:"h"`
}

func (c *queryCursor) valid() bool {
	return isUUID(c.ID) && (c.Value == nil || validText(*c.Value)) && c.Hash != ""
}

// queryItems implements POST /v1/items/query (specs/filters.md).
func (a *API) queryItems(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireScope(w, r, "items:read")
	if !ok {
		return
	}
	var after queryCursor
	limit, hasCursor, err := paging(r, &after)
	if err != nil {
		a.pagingProblem(w, r, err)
		return
	}
	var body itemQueryJSON
	if !a.decodeJSONBody(w, r, &body, false) {
		return
	}
	now := a.opts.Clock.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if body.Today != nil {
		d, err := time.Parse(time.DateOnly, *body.Today)
		if err != nil {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/today")
			return
		}
		today = d
	}
	var order filter.Order
	if body.OrderBy != nil {
		if order, ok = filter.ParseOrder(body.OrderBy.Field, body.OrderBy.Direction); !ok {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/order_by")
			return
		}
	} else {
		order, _ = filter.ParseOrder("", "")
	}
	raw := body.Filter
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		raw = json.RawMessage(`{"all":[]}`)
	}
	v := p.Viewer(now)
	f, err := filter.Parse(raw, filter.Moment{Today: today, Now: now, Me: v.ActorID})
	var invalid *filter.Error
	if errors.As(err, &invalid) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "filter.invalid", invalid.Pointer)
		return
	}
	canonical, _ := json.Marshal(body)
	sum := sha256.Sum256(canonical)
	hash := hex.EncodeToString(sum[:8])
	var cursor *store.QueryCursor
	if hasCursor {
		if after.Hash != hash {
			writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.cursor_invalid")
			return
		}
		cursor = &store.QueryCursor{Value: after.Value, ID: after.ID}
	}
	ws, _ := WorkspaceFrom(r.Context())
	items, keys, err := ws.DB.QueryItems(r.Context(), v, f, order, body.IncludeArchived, cursor, limit+1)
	if errors.Is(err, store.ErrBadCursor) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.cursor_invalid")
		return
	}
	if err != nil {
		a.internalError(w, r, "query items", err)
		return
	}
	out := itemListJSON{Items: []wire.Item{}}
	if len(items) > limit {
		items = items[:limit]
		out.NextCursor = encodeCursor(r, queryCursor{Value: keys[limit-1], ID: items[limit-1].ID, Hash: hash})
	}
	for _, it := range items {
		out.Items = append(out.Items, wire.FromItem(it))
	}
	writeJSON(w, http.StatusOK, out)
}
