package api

import (
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// Limits of an assistSetup request (specs/assistant.md, Request).
const (
	assistantMaxBodyBytes   = 256 << 10
	assistantMaxMessages    = 40
	assistantMaxMessageText = 8000
)

var assistantLocale = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*$`)

// assistantRequest is the body of POST /v1/assistant/setup.
type assistantRequest struct {
	Messages []struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"messages"`
	Locale      string  `json:"locale"`
	ChangeSetID *string `json:"change_set_id"`
}

// invalid returns the JSON pointer of the first part of the request that
// doesn't fit AssistantSetupRequest, or "".
func (q assistantRequest) invalid() string {
	n := len(q.Messages)
	if n == 0 || n > assistantMaxMessages {
		return "/messages"
	}
	for i, m := range q.Messages {
		at := "/messages/" + strconv.Itoa(i)
		switch {
		case m.Role != "user" && m.Role != "assistant":
			return at + "/role"
		case (i == 0 || i == n-1) && m.Role != "user":
			return at + "/role"
		case m.Content == "" || utf8.RuneCountInString(m.Content) > assistantMaxMessageText:
			return at + "/content"
		}
	}
	if len(q.Locale) > 35 || !assistantLocale.MatchString(q.Locale) {
		return "/locale"
	}
	if q.ChangeSetID != nil && !isUUID(*q.ChangeSetID) {
		return "/change_set_id"
	}
	return ""
}

// assistSetup is POST /v1/assistant/setup (specs/assistant.md). Until the
// assistant is served, every valid request from an owner or admin answers
// that no chat model is available.
func (a *API) assistSetup(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	if r.ContentLength > assistantMaxBodyBytes {
		writeProblem(w, r, a.opts.Messages, http.StatusRequestEntityTooLarge, "problem.too_large")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, assistantMaxBodyBytes)
	var q assistantRequest
	if !a.decodeJSONBody(w, r, &q, false) {
		return
	}
	if at := q.invalid(); at != "" {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", at)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeProblem(w, r, a.opts.Messages, http.StatusConflict, "assistant.chat_unavailable")
}
