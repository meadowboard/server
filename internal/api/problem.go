package api

import (
	"encoding/json"
	"net/http"
)

// Messages looks up a localised message for a request's Accept-Language.
// *locales.Catalog implements it.
type Messages interface {
	Message(acceptLanguage, key string) string
}

// Problem is an RFC 9457 problem document with a localisable reason_key,
// as defined by the Problem schema in specs/openapi/v1.yaml.
type Problem struct {
	Type      string `json:"type"`
	Title     string `json:"title"`
	Status    int    `json:"status"`
	Detail    string `json:"detail,omitempty"`
	Instance  string `json:"instance,omitempty"` // urn:uuid:<request id>
	ReasonKey string `json:"reason_key"`
}

// problemTypeBase is the URI prefix of problem types. Each reason_key has
// its own type URI.
const problemTypeBase = "https://meadowboard.com/problems/"

// writeProblem writes a problem document whose title is the localised
// message for reasonKey.
func writeProblem(w http.ResponseWriter, r *http.Request, msgs Messages, status int, reasonKey string) {
	writeProblemDetail(w, r, msgs, status, reasonKey, "")
}

// writeProblemDetail writes a problem document with a detail, such as the
// JSON pointer of an invalid mutation argument.
func writeProblemDetail(w http.ResponseWriter, r *http.Request, msgs Messages, status int, reasonKey, detail string) {
	p := Problem{
		Type:      problemTypeBase + reasonKey,
		Title:     msgs.Message(r.Header.Get("Accept-Language"), reasonKey),
		Status:    status,
		Detail:    detail,
		ReasonKey: reasonKey,
	}
	if id := RequestIDFrom(r.Context()); id != "" {
		p.Instance = "urn:uuid:" + id
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Content-Language", "en")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(p)
}
