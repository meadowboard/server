package mutate

import (
	"context"
	"errors"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

func worklogSubject(w store.Worklog) store.Subject {
	return store.Subject{Kind: "worklog", ID: w.ID, ProjectID: w.ProjectID}
}

type logWorkArgs struct {
	WorklogID string `json:"worklog_id"`
	ItemID    string `json:"item_id"`
	Minutes   int    `json:"minutes"`
	SpentOn   string `json:"spent_on"`
	Note      string `json:"note"`
	SpentBy   string `json:"spent_by"`
}

// logWork implements specs/mutations/logWork.md.
func logWork(ctx context.Context, m *Mutation) error {
	var a logWorkArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if a.Minutes < 1 || a.Minutes > 1440 {
		return InvalidArg("/minutes")
	}
	spentOn, err := parseDate(a.SpentOn, "/spent_on")
	if err != nil {
		return err
	}
	a.Note = domain.NormalizeText(a.Note)
	if !domain.TextLengthBetween(a.Note, 0, 2000) {
		return InvalidArg("/note")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "worklogs", a.WorklogID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/worklog_id"}
	}
	principal := m.Caller.Viewer.PrincipalID
	if principal == "" {
		principal = m.Caller.Actor.ID
	}
	spentBy := m.Caller.Actor.ID
	switch a.SpentBy {
	case "", "actor":
	case "principal":
		spentBy = principal
	default:
		return InvalidArg("/spent_by")
	}
	w := store.Worklog{ID: a.WorklogID, ItemID: it.ID, ProjectID: it.ProjectID, ActorID: m.Caller.Actor.ID, OnBehalfOfID: principal, SpentByID: spentBy,
		Minutes: a.Minutes, SpentOn: spentOn, Note: a.Note, CreatedAt: m.Now}
	if err := m.Tx.InsertWorklog(ctx, w); err != nil {
		return err
	}
	return m.Emit(ctx, "worklog.logged", worklogSubject(w), struct {
		Worklog wire.Worklog `json:"worklog"`
	}{wire.FromWorklog(w)})
}

// deleteWorklog implements specs/mutations/deleteWorklog.md.
func deleteWorklog(ctx context.Context, m *Mutation) error {
	var a struct {
		WorklogID string `json:"worklog_id"`
	}
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	w, err := m.Tx.LockWorklog(ctx, m.Caller.Viewer, a.WorklogID)
	if errors.Is(err, store.ErrNotFound) {
		// Deleting again, or after the item was deleted, is applied
		// without an event.
		if deleted, err := m.Tx.WasDeleted(ctx, "worklog", a.WorklogID); err != nil || deleted {
			return err
		}
		if gone, err := m.Tx.ItemOfChildDeleted(ctx, "worklog", a.WorklogID); err != nil || gone {
			return err
		}
		return m.Reject("worklog.not_found")
	}
	if err != nil {
		return err
	}
	if _, err := lockOpenProject(ctx, m, w.ProjectID); err != nil {
		return err
	}
	self := m.Caller.Actor.ID
	if role := m.Caller.Viewer.Role; w.ActorID != self && w.OnBehalfOfID != self && role != "owner" && role != "admin" {
		return m.Reject("worklog.not_allowed")
	}
	if err := m.Tx.DeleteWorklog(ctx, w.ID); err != nil {
		return err
	}
	return m.Emit(ctx, "worklog.deleted", worklogSubject(w), struct {
		ItemID string `json:"item_id"`
	}{w.ItemID})
}
