package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

var (
	errBadPaging = errors.New("api: invalid query parameter")
	errBadCursor = errors.New("api: invalid cursor")
)

// cursorEnvelope is what a cursor holds: the position to continue from and
// the filters it was issued for, so that a cursor can't be reused with
// other filters.
type cursorEnvelope struct {
	Position json.RawMessage `json:"p"`
	Filters  string          `json:"f,omitempty"`
}

// filtersOf returns the request's query parameters other than cursor and
// limit, in a canonical form.
func filtersOf(r *http.Request) string {
	q := r.URL.Query()
	q.Del("cursor")
	q.Del("limit")
	return q.Encode()
}

// paging reads the cursor and limit query parameters. The cursor is
// decoded into after, which is left untouched when there is no cursor.
// Cursors are opaque to clients: base64url-encoded JSON. A malformed
// cursor, or one issued for other filters, is errBadCursor.
func paging(r *http.Request, after any) (limit int, hasCursor bool, err error) {
	q := r.URL.Query()
	limit = defaultLimit
	if s := q.Get("limit"); s != "" {
		limit, err = strconv.Atoi(s)
		if err != nil || limit < 1 || limit > maxLimit {
			return 0, false, errBadPaging
		}
	}
	c := q.Get("cursor")
	if c == "" {
		return limit, false, nil
	}
	var env cursorEnvelope
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || json.Unmarshal(raw, &env) != nil || env.Filters != filtersOf(r) || json.Unmarshal(env.Position, after) != nil {
		return 0, false, errBadCursor
	}
	if c, ok := after.(interface{ valid() bool }); ok && !c.valid() {
		return 0, false, errBadCursor
	}
	return limit, true, nil
}

// validText reports whether s can be compared with a text column: valid
// UTF-8 without NUL bytes, which Postgres text can't hold.
func validText(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }

// encodeCursor returns the opaque cursor for a position in the results of
// request r.
func encodeCursor(r *http.Request, position any) *string {
	pos, _ := json.Marshal(position)
	raw, _ := json.Marshal(cursorEnvelope{Position: pos, Filters: filtersOf(r)})
	s := base64.RawURLEncoding.EncodeToString(raw)
	return &s
}

// pagingProblem answers a paging error: problem.cursor_invalid for a bad
// cursor and problem.bad_request otherwise.
func (a *API) pagingProblem(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errBadCursor) {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.cursor_invalid")
		return
	}
	writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
}

// isUUID reports whether s is a UUID in canonical form. Ids that aren't are
// reported as not found without querying the database.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	_, err := uuid.Parse(s)
	return err == nil
}
