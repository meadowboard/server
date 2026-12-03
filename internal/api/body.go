package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"
)

// maxBodyBytes is the largest request body any operation accepts
// (specs/api-conventions.md, Requests).
const maxBodyBytes = 1 << 20

// decodeJSONBody reads a JSON request body into v following
// specs/api-conventions.md: the media type must be application/json, the
// body at most 1 MiB of valid UTF-8, and unknown fields are rejected. On
// failure it writes the problem and returns false. With optional, a
// request without a body leaves v unchanged and succeeds.
func (a *API) decodeJSONBody(w http.ResponseWriter, r *http.Request, v any, optional bool) bool {
	if optional && r.ContentLength == 0 && r.Header.Get("Content-Type") == "" {
		return true
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeProblem(w, r, a.opts.Messages, http.StatusUnsupportedMediaType, "problem.unsupported_media_type")
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeProblem(w, r, a.opts.Messages, http.StatusRequestEntityTooLarge, "problem.too_large")
		return false
	case err != nil || !utf8.Valid(raw):
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return false
	case optional && len(bytes.TrimSpace(raw)) == 0:
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if field, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/"+strings.Trim(field, `"`))
			return false
		}
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return false
	}
	if dec.More() {
		writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
		return false
	}
	return true
}
