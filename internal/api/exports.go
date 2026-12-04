package api

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/server/internal/store"
)

// downloadURLLifetime is how long a download URL works (specs/export.md).
const downloadURLLifetime = 24 * time.Hour

// exportJobJSON is the ExportJob schema.
type exportJobJSON struct {
	ID          string         `json:"id"`
	Status      string         `json:"status"`
	CreatedAt   time.Time      `json:"created_at"`
	Seq         *int64         `json:"seq"`
	Counts      map[string]int `json:"counts,omitempty"`
	DownloadURL *string        `json:"download_url"`
	ExpiresAt   *time.Time     `json:"expires_at"`
}

func (a *API) exportJob(r *http.Request, j store.ExportJob) exportJobJSON {
	out := exportJobJSON{ID: j.ID, Status: j.Status, CreatedAt: j.CreatedAt.UTC(), Seq: j.Seq, Counts: j.Counts, ExpiresAt: utc(j.ExpiresAt)}
	now := a.opts.Clock.Now()
	switch {
	case j.Status != "ready":
	case j.ExpiresAt != nil && !now.Before(*j.ExpiresAt), !j.HasDocument:
		out.Status = "expired"
	default:
		exp := now.Add(downloadURLLifetime)
		if exp.After(*j.ExpiresAt) {
			exp = *j.ExpiresAt
		}
		u := issuer(r) + "/v1/exports/" + j.ID + "/download?token=" + url.QueryEscape(downloadToken(j, exp.Unix()))
		out.DownloadURL = &u
	}
	return out
}

func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// downloadToken signs an export's download URL until exp (Unix seconds).
func downloadToken(j store.ExportJob, exp int64) string {
	mac := hmac.New(sha256.New, j.DownloadKey)
	mac.Write([]byte(j.ID + "." + strconv.FormatInt(exp, 10)))
	return strconv.FormatInt(exp, 10) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// createExport is POST /v1/exports.
func (a *API) createExport(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	if !p.Has("projects:read") || !p.Has("items:read") {
		writeProblem(w, r, a.opts.Messages, http.StatusForbidden, "permission.scope_missing")
		return
	}
	var in struct {
		Projects      []string `json:"projects"`
		IncludeEvents bool     `json:"include_events"`
	}
	if !a.decodeJSONBody(w, r, &in, true) {
		return
	}
	if in.Projects != nil && (len(in.Projects) == 0 || len(in.Projects) > 1000) {
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/projects")
		return
	}
	for i, id := range in.Projects {
		if !isUUID(id) || slices.Contains(in.Projects[:i], id) {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "/projects/"+strconv.Itoa(i))
			return
		}
	}
	ws, _ := WorkspaceFrom(r.Context())
	now := a.opts.Clock.Now()
	v := p.Viewer(now)
	for _, id := range in.Projects {
		if _, err := ws.DB.GetProject(r.Context(), v, id); errors.Is(err, store.ErrNotFound) {
			writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "project.not_found")
			return
		} else if err != nil {
			a.internalError(w, r, "get project", err)
			return
		}
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	job := store.ExportJob{ID: a.opts.IDs.NewID().String(), ActorID: p.Actor.ID, OnBehalfOfID: p.OnBehalfOfID, Role: p.Role,
		Scopes: p.Scopes, AllScopes: p.AllScopes, Projects: in.Projects, IncludeEvents: in.IncludeEvents, Status: "running",
		DownloadKey: key, CreatedAt: now}
	err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error {
		if err := tx.InsertExport(r.Context(), job); err != nil {
			return err
		}
		payload, err := json.Marshal(struct {
			Projects      []string `json:"projects"`
			IncludeEvents bool     `json:"include_events"`
		}{in.Projects, in.IncludeEvents})
		if err != nil {
			return err
		}
		_, err = tx.AppendEvent(r.Context(), store.NewEvent{ID: a.opts.IDs.NewID().String(), Type: "export.created", SchemaVersion: 1,
			ActorID: p.Actor.ID, OnBehalfOfID: p.OnBehalfOfID, Subject: store.Subject{Kind: "export", ID: job.ID}, Payload: payload, OccurredAt: now})
		return err
	})
	if err != nil {
		a.internalError(w, r, "create export", err)
		return
	}
	a.streams.notify(ws.ID)
	writeJSON(w, http.StatusAccepted, a.exportJob(r, job))
}

// getExport is GET /v1/exports/{exportId}. Only the caller who started
// the export may read it.
func (a *API) getExport(w http.ResponseWriter, r *http.Request) {
	p, _ := PrincipalFrom(r.Context())
	id := r.PathValue("exportId")
	ws, _ := WorkspaceFrom(r.Context())
	var job store.ExportJob
	err := store.ErrNotFound
	if isUUID(id) {
		job, err = ws.DB.GetExport(r.Context(), id)
	}
	if err == nil && (job.ActorID != p.Actor.ID || job.OnBehalfOfID != p.OnBehalfOfID) {
		err = store.ErrNotFound
	}
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "export.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get export", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, a.exportJob(r, job))
}

// downloadExport is GET /v1/exports/{exportId}/download, the signed
// download URL. It needs no other credentials.
func (a *API) downloadExport(w http.ResponseWriter, r *http.Request) {
	notFound := func() { writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "export.not_found") }
	id := r.PathValue("exportId")
	token := r.URL.Query().Get("token")
	expRaw, _, ok := strings.Cut(token, ".")
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if !isUUID(id) || !ok || err != nil || !a.opts.Clock.Now().Before(time.Unix(exp, 0)) {
		notFound()
		return
	}
	ws, _ := WorkspaceFrom(r.Context())
	job, err := ws.DB.GetExport(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		notFound()
		return
	}
	if err != nil {
		a.internalError(w, r, "get export", err)
		return
	}
	if !hmac.Equal([]byte(downloadToken(job, exp)), []byte(token)) || job.ExpiresAt == nil || !a.opts.Clock.Now().Before(*job.ExpiresAt) {
		notFound()
		return
	}
	doc, err := ws.DB.ExportDocument(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		notFound()
		return
	}
	if err != nil {
		a.internalError(w, r, "read export", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="meadowboard-export-`+id+`.json"`)
	w.Header().Add("Vary", "Accept-Encoding")
	if acceptsGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(doc)))
		_, _ = w.Write(doc)
		return
	}
	zr, err := gzip.NewReader(bytes.NewReader(doc))
	if err != nil {
		a.internalError(w, r, "read export", err)
		return
	}
	_, _ = io.Copy(w, zr) //nolint:gosec // the document was compressed by this server
}

func acceptsGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		enc, q, _ := strings.Cut(strings.TrimSpace(part), ";")
		if strings.EqualFold(strings.TrimSpace(enc), "gzip") && strings.ReplaceAll(strings.TrimSpace(q), " ", "") != "q=0" {
			return true
		}
	}
	return false
}
