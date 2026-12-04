package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/meadowboard/server/internal/importer"
	"github.com/meadowboard/server/internal/store"
)

// maxActorMapBytes bounds the actor_map part of an import upload.
const maxActorMapBytes = 1 << 20

// importJobJSON is the ImportJob schema.
type importJobJSON struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	DryRun     bool            `json:"dry_run"`
	CreatedAt  time.Time       `json:"created_at"`
	FinishedAt *time.Time      `json:"finished_at"`
	Counts     map[string]int  `json:"counts"`
	Problems   json.RawMessage `json:"problems"`
}

func importJob(j store.ImportJob) importJobJSON {
	out := importJobJSON{ID: j.ID, Status: j.Status, DryRun: j.DryRun, CreatedAt: j.CreatedAt.UTC(), FinishedAt: utc(j.FinishedAt),
		Counts: j.Counts, Problems: j.Problems}
	if out.Counts == nil {
		out.Counts = map[string]int{}
	}
	if out.Problems == nil {
		out.Problems = json.RawMessage(`[]`)
	}
	return out
}

// createImport is POST /v1/imports. It stores the document and answers at
// once; the import worker validates and writes it.
func (a *API) createImport(w http.ResponseWriter, r *http.Request) {
	p, ok := a.requireSessionAdmin(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var dryRun, remap bool
	switch q.Get("dry_run") {
	case "", "false":
	case "true":
		dryRun = true
	default:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "dry_run")
		return
	}
	switch q.Get("id_conflict") {
	case "", "reject":
	case "remap":
		remap = true
	default:
		writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "id_conflict")
		return
	}

	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	tooLarge := func() { writeProblem(w, r, a.opts.Messages, http.StatusRequestEntityTooLarge, "import.too_large") }
	// copyDocument compresses the document as it arrives. It reports false
	// when it has answered.
	copyDocument := func(src io.Reader) bool {
		n, err := io.Copy(zw, io.LimitReader(src, importer.MaxDocumentBytes+1))
		var mbe *http.MaxBytesError
		switch {
		case errors.As(err, &mbe), n > importer.MaxDocumentBytes:
			tooLarge()
			return false
		case err != nil:
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "document")
			return false
		}
		return true
	}
	var actorMap map[string]string
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch {
	case err == nil && mt == "application/json":
		if !copyDocument(http.MaxBytesReader(w, r.Body, importer.MaxDocumentBytes+1)) {
			return
		}
	case err == nil && mt == "multipart/form-data":
		r.Body = http.MaxBytesReader(w, r.Body, importer.MaxDocumentBytes+2*maxActorMapBytes)
		mr, err := r.MultipartReader()
		if err != nil {
			writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
			return
		}
		var haveDocument bool
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				tooLarge()
				return
			}
			if err != nil {
				writeProblem(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request")
				return
			}
			switch part.FormName() {
			case "document":
				if haveDocument {
					writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "document")
					return
				}
				haveDocument = true
				if !copyDocument(part) {
					return
				}
			case "actor_map":
				raw, err := io.ReadAll(io.LimitReader(part, maxActorMapBytes+1))
				if err != nil || len(raw) > maxActorMapBytes || json.Unmarshal(raw, &actorMap) != nil || !validActorMap(actorMap) {
					writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "actor_map")
					return
				}
			default:
				writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", part.FormName())
				return
			}
		}
		if !haveDocument {
			writeProblemDetail(w, r, a.opts.Messages, http.StatusBadRequest, "problem.bad_request", "document")
			return
		}
	default:
		writeProblem(w, r, a.opts.Messages, http.StatusUnsupportedMediaType, "problem.unsupported_media_type")
		return
	}
	if err := zw.Close(); err != nil {
		a.internalError(w, r, "compress import", err)
		return
	}

	ws, _ := WorkspaceFrom(r.Context())
	job := store.ImportJob{ID: a.opts.IDs.NewID().String(), ActorID: p.Actor.ID, OnBehalfOfID: p.OnBehalfOfID, DryRun: dryRun, Remap: remap,
		ActorMap: actorMap, Status: "validating", CreatedAt: a.opts.Clock.Now()}
	if err := ws.DB.InTx(r.Context(), func(tx *store.Tx) error { return tx.InsertImport(r.Context(), job, gz.Bytes()) }); err != nil {
		a.internalError(w, r, "create import", err)
		return
	}
	writeJSON(w, http.StatusAccepted, importJob(job))
}

func validActorMap(m map[string]string) bool {
	if m == nil {
		return false
	}
	for k, v := range m {
		if !isUUID(k) || !isUUID(v) {
			return false
		}
	}
	return true
}

// getImport is GET /v1/imports/{importId}, for owners and admins.
func (a *API) getImport(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.requireSessionAdmin(w, r); !ok {
		return
	}
	id := r.PathValue("importId")
	ws, _ := WorkspaceFrom(r.Context())
	var job store.ImportJob
	err := store.ErrNotFound
	if isUUID(id) {
		job, err = ws.DB.GetImport(r.Context(), id)
	}
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, r, a.opts.Messages, http.StatusNotFound, "import.not_found")
		return
	}
	if err != nil {
		a.internalError(w, r, "get import", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, importJob(job))
}
