package mutate

import (
	"context"
	"net/http"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// Handlers returns the handlers of every mutation the server implements.
func Handlers() map[string]Handler {
	return map[string]Handler{
		"createProject":              createProject,
		"changeMemberRole":           changeMemberRole,
		"removeMember":               removeMember,
		"inviteMember":               inviteMember,
		"revokeInvitation":           revokeInvitation,
		"updateProject":              updateProject,
		"archiveProject":             archiveProject,
		"unarchiveProject":           unarchiveProject,
		"addProjectMember":           addProjectMember,
		"removeProjectMember":        removeProjectMember,
		"createStatus":               createStatus,
		"updateStatus":               updateStatus,
		"deleteStatus":               deleteStatus,
		"createLabel":                createLabel,
		"updateLabel":                updateLabel,
		"deleteLabel":                deleteLabel,
		"createCycle":                createCycle,
		"updateCycle":                updateCycle,
		"deleteCycle":                deleteCycle,
		"createRelease":              createRelease,
		"updateRelease":              updateRelease,
		"shipRelease":                shipRelease,
		"reopenRelease":              reopenRelease,
		"deleteRelease":              deleteRelease,
		"createItem":                 createItem,
		"setStatus":                  setStatus,
		"assign":                     assign,
		"updateItemFields":           updateItemFields,
		"addLabel":                   addLabel,
		"removeLabel":                removeLabel,
		"moveItem":                   moveItem,
		"deleteItem":                 deleteItem,
		"linkItems":                  linkItems,
		"unlinkItems":                unlinkItems,
		"addComment":                 addComment,
		"editComment":                editComment,
		"deleteComment":              deleteComment,
		"addAttachment":              addAttachment,
		"removeAttachment":           removeAttachment,
		"setConfidential":            setConfidential,
		"grantItemAccess":            grantItemAccess,
		"revokeItemAccess":           revokeItemAccess,
		"setCustomFieldValue":        setCustomFieldValue,
		"createProposal":             createProposal,
		"approveProposal":            approveProposal,
		"rejectProposal":             rejectProposal,
		"createAgent":                createAgent,
		"updateAgent":                updateAgent,
		"disableAgent":               disableAgent,
		"enableAgent":                enableAgent,
		"watchItem":                  watchItem,
		"unwatchItem":                unwatchItem,
		"markNotificationsRead":      markNotificationsRead,
		"setNotificationPreferences": setNotificationPreferences,
	}
}

type createProjectArgs struct {
	ProjectID  string `json:"project_id"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
}

type projectCreatedPayload struct {
	Project  wire.Project  `json:"project"`
	Statuses []wire.Status `json:"statuses"`
}

// createProject implements specs/mutations/createProject.md.
func createProject(ctx context.Context, m *Mutation) error {
	var a createProjectArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	a.Name = domain.NormalizeText(a.Name)
	if !domain.TextLengthBetween(a.Name, 1, 200) {
		return InvalidArg("/name")
	}
	if a.Visibility == "" {
		a.Visibility = "workspace"
	}
	if m.Caller.Viewer.Role == "guest" {
		return Reject(http.StatusForbidden, "permission.denied")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "projects", a.ProjectID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/project_id"}
	}
	if taken, err := m.Tx.ProjectKeyTaken(ctx, a.Key); err != nil {
		return err
	} else if taken {
		return m.Reject("project.key_taken")
	}

	p := store.Project{ID: a.ProjectID, Key: a.Key, Name: a.Name, Visibility: a.Visibility, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertProject(ctx, p); err != nil {
		return err
	}
	payload := projectCreatedPayload{Project: wire.FromProject(p)}
	for _, d := range domain.DefaultStatuses() {
		key := d.NameKey
		s := store.Status{ID: m.NewID(), ProjectID: p.ID, NameKey: &key, Category: d.Category, Position: d.Position, Version: 1}
		if err := m.Tx.InsertStatus(ctx, s, m.Now); err != nil {
			return err
		}
		payload.Statuses = append(payload.Statuses, wire.FromStatus(s))
	}
	if a.Visibility == "private" {
		members := []string{m.Caller.Viewer.PrincipalID}
		if m.Caller.Actor.ID != m.Caller.Viewer.PrincipalID {
			members = append(members, m.Caller.Actor.ID)
		}
		for _, id := range members {
			if err := m.Tx.AddProjectMember(ctx, p.ID, id, m.Caller.Actor.ID, m.Now); err != nil {
				return err
			}
		}
	}
	return m.Emit(ctx, "project.created", store.Subject{Kind: "project", ID: p.ID, ProjectID: p.ID}, payload)
}
