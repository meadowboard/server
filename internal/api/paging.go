package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

var errBadPaging = errors.New("api: invalid query parameter")

// paging reads the cursor and limit query parameters. The cursor is
// decoded into after, which is left untouched when there is no cursor.
// Cursors are opaque to clients: base64url-encoded JSON.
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
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil || json.Unmarshal(raw, after) != nil {
		return 0, false, errBadPaging
	}
	return limit, true, nil
}

// encodeCursor returns the opaque cursor for a position.
func encodeCursor(position any) *string {
	raw, _ := json.Marshal(position)
	s := base64.RawURLEncoding.EncodeToString(raw)
	return &s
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
