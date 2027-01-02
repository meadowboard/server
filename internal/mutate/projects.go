package mutate

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

// Handlers returns the handlers of every mutation the server implements.
func Handlers() map[string]Handler {
	return map[string]Handler{
		"createProject":              createProject,
		"createTeam":                 createTeam,
		"updateTeam":                 updateTeam,
		"deleteTeam":                 deleteTeam,
		"addTeamMember":              addTeamMember,
		"removeTeamMember":           removeTeamMember,
		"createView":                 createView,
		"updateView":                 updateView,
		"deleteView":                 deleteView,
		"setFavorites":               setFavorites,
		"setPreferences":             setPreferences,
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
		"postProjectUpdate":          postProjectUpdate,
		"deleteProjectUpdate":        deleteProjectUpdate,
		"createDocument":             createDocument,
		"updateDocument":             updateDocument,
		"deleteDocument":             deleteDocument,
		"logWork":                    logWork,
		"deleteWorklog":              deleteWorklog,
		"eraseItem":                  eraseItem,
		"eraseComment":               eraseComment,
		"eraseDocument":              eraseDocument,
		"eraseProjectUpdate":         eraseProjectUpdate,
		"setErasureHold":             setErasureHold,
		"erasePerson":                erasePerson,
		"startTimer":                 startTimer,
		"stopTimer":                  stopTimer,
		"discardTimer":               discardTimer,
		"addProjectLink":             addProjectLink,
		"removeProjectLink":          removeProjectLink,
		"createItemTemplate":         createItemTemplate,
		"updateItemTemplate":         updateItemTemplate,
		"deleteItemTemplate":         deleteItemTemplate,
		"createIntake":               createIntake,
		"updateIntake":               updateIntake,
		"deleteIntake":               deleteIntake,
		"submitRequest":              submitRequest,
		"addContactMessage":          addContactMessage,
		"replyToRequest":             replyToRequest,
		"addRequestNote":             addRequestNote,
		"setRequestState":            setRequestState,
		"assignRequest":              assignRequest,
		"acceptHeldSubmission":       acceptHeldSubmission,
		"declineHeldSubmission":      declineHeldSubmission,
		"blockContact":               blockContact,
		"linkRequestItem":            linkRequestItem,
		"unlinkRequestItem":          unlinkRequestItem,
		"createInitiative":           createInitiative,
		"updateInitiative":           updateInitiative,
		"deleteInitiative":           deleteInitiative,
		"addInitiativeProject":       changeInitiativeProject(true),
		"removeInitiativeProject":    changeInitiativeProject(false),
		"createItem":                 createItem,
		"setStatus":                  setStatus,
		"assign":                     assign,
		"claimItem":                  claimItem,
		"setItemRecurrence":          setItemRecurrence,
		"releaseClaim":               releaseClaim,
		"addCriterion":               addCriterion,
		"updateCriterion":            updateCriterion,
		"removeCriterion":            removeCriterion,
		"updateItemFields":           updateItemFields,
		"addLabel":                   addLabel,
		"removeLabel":                removeLabel,
		"moveItem":                   moveItem,
		"deleteItem":                 deleteItem,
		"archiveItem":                archiveItem,
		"unarchiveItem":              unarchiveItem,
		"linkItems":                  linkItems,
		"unlinkItems":                unlinkItems,
		"addComment":                 addComment,
		"editComment":                editComment,
		"addReaction":                addReaction,
		"removeReaction":             removeReaction,
		"resolveComment":             resolveComment,
		"unresolveComment":           unresolveComment,
		"deleteComment":              deleteComment,
		"addAttachment":              addAttachment,
		"removeAttachment":           removeAttachment,
		"setConfidential":            setConfidential,
		"grantItemAccess":            grantItemAccess,
		"revokeItemAccess":           revokeItemAccess,
		"setCustomFieldValue":        setCustomFieldValue,
		"createProposal":             createProposal,
		"createChangeSet":            createChangeSet,
		"updateWorkspaceSettings":    updateWorkspaceSettings,
		"createField":                createField,
		"updateField":                updateField,
		"reorderFields":              reorderFields,
		"archiveField":               archiveField,
		"unarchiveField":             unarchiveField,
		"updateChangeSet":            updateChangeSet,
		"discardChangeSet":           discardChangeSet,
		"applyChangeSet":             applyChangeSet,
		"revertChangeSet":            revertChangeSet,
		"approveProposal":            approveProposal,
		"rejectProposal":             rejectProposal,
		"reopenProposal":             reopenProposal,
		"createAgent":                createAgent,
		"createAutomation":           createAutomation,
		"updateAutomation":           updateAutomation,
		"deleteAutomation":           deleteAutomation,
		"updateAgent":                updateAgent,
		"disableAgent":               disableAgent,
		"pauseAgent":                 pauseAgent,
		"resumeAgent":                resumeAgent,
		"enableAgent":                enableAgent,
		"watchItem":                  watchItem,
		"unwatchItem":                unwatchItem,
		"followProject":              followProject,
		"unfollowProject":            unfollowProject,
		"markNotificationsRead":      markNotificationsRead,
		"markNotificationsUnread":    markNotificationsUnread,
		"archiveNotifications":       archiveNotifications,
		"unarchiveNotifications":     unarchiveNotifications,
		"snoozeNotifications":        snoozeNotifications,
		"unsnoozeNotifications":      unsnoozeNotifications,
		"setNotificationPreferences": setNotificationPreferences,
	}
}

type createProjectArgs struct {
	ProjectID     string   `json:"project_id"`
	Key           string   `json:"key"`
	Name          string   `json:"name"`
	Visibility    string   `json:"visibility"`
	Icon          *string  `json:"icon"`
	StartsOn      *string  `json:"starts_on"`
	TargetOn      *string  `json:"target_on"`
	State         string   `json:"state"`
	EstimateScale string   `json:"estimate_scale"`
	Method        string   `json:"method"`
	DescriptionMD string   `json:"description_md"`
	LeadActorID   *string  `json:"lead_actor_id"`
	Features      []string `json:"features"`
	TeamID        *string  `json:"team_id"`
	// StatusIDs are the ids of the default statuses, by category; the
	// server chooses those left out.
	StatusIDs map[string]string `json:"status_ids"`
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
	if !domain.TextLengthBetween(a.DescriptionMD, 0, 20000) {
		return InvalidArg("/description_md")
	}
	if a.Method == "" {
		a.Method = "relay"
	} else if !domain.IsProjectMethod(a.Method) {
		return InvalidArg("/method")
	}
	features := domain.MethodFeatures(a.Method)
	if a.Features != nil {
		var ok bool
		if features, ok = domain.NormalizeProjectFeatures(a.Features); !ok {
			return InvalidArg("/features")
		}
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

	if _, ok := a.StatusIDs["review"]; ok && a.Method != "relay" {
		return InvalidArg("/status_ids/review") // only relay projects get a review status
	}
	var seen []string
	for _, d := range domain.MethodStatuses(a.Method) {
		c := d.Category
		id, ok := a.StatusIDs[c]
		if !ok {
			continue
		}
		id = strings.ToLower(id)
		if id == strings.ToLower(a.ProjectID) || slices.Contains(seen, id) {
			return InvalidArg("/status_ids/" + c)
		}
		if taken, err := m.Tx.EntityIDTaken(ctx, "statuses", id); err != nil {
			return err
		} else if taken {
			return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/status_ids/" + c}
		}
		seen = append(seen, id)
	}

	if a.Icon != nil && !domain.IsReactionEmoji(*a.Icon) {
		return InvalidArg("/icon")
	}
	starts, err := parseOptionalDate(a.StartsOn)
	if err != nil {
		return InvalidArg("/starts_on")
	}
	target, err := parseOptionalDate(a.TargetOn)
	if err != nil {
		return InvalidArg("/target_on")
	}
	if !domain.DatesInOrder(starts, target) {
		return m.Reject("project.dates_invalid")
	}
	if a.State == "" {
		a.State = "active"
	} else if !domain.IsProjectState(a.State) {
		return InvalidArg("/state")
	}
	if a.EstimateScale == "" {
		a.EstimateScale = "points"
	} else if !domain.IsEstimateScale(a.EstimateScale) {
		return InvalidArg("/estimate_scale")
	}
	lead := deref(a.LeadActorID)
	if lead != "" {
		// The project doesn't exist yet: a lead who isn't the caller must be
		// a member or above, who can see every non-private project and is
		// added to a private one below.
		l, err := m.DB.GetActor(ctx, lead)
		if errors.Is(err, store.ErrNotFound) || (err == nil && !memberActor(l)) {
			return m.Reject("project.lead_invalid")
		} else if err != nil {
			return err
		}
		role, err := m.RoleOf(ctx, l)
		if errors.Is(err, store.ErrNotFound) || (err == nil && role == "guest" && a.Visibility != "public") {
			return m.Reject("project.lead_invalid")
		} else if err != nil {
			return err
		}
	}
	team := deref(a.TeamID)
	if team != "" {
		if err := projectTeam(ctx, m, team); err != nil {
			return err
		}
	}
	p := store.Project{ID: a.ProjectID, Key: a.Key, Name: a.Name, Visibility: a.Visibility, Icon: deref(a.Icon), StartsOn: starts, TargetOn: target, State: a.State, EstimateScale: a.EstimateScale, Method: a.Method,
		DescriptionMD: domain.NormalizeMarkdown(a.DescriptionMD), LeadActorID: lead, Features: features, TeamID: team, CreatedAt: m.Now, UpdatedAt: m.Now, Version: 1}
	if err := m.Tx.InsertProject(ctx, p); err != nil {
		return err
	}
	payload := projectCreatedPayload{Project: wire.FromProject(p)}
	for _, d := range domain.MethodStatuses(a.Method) {
		key := d.NameKey
		id, ok := a.StatusIDs[d.Category]
		if id = strings.ToLower(id); !ok {
			id = m.NewID()
		}
		s := store.Status{ID: id, ProjectID: p.ID, NameKey: &key, Category: d.Category, Position: d.Position, Version: 1}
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
		if lead != "" && !slices.Contains(members, lead) {
			members = append(members, lead)
		}
		for _, id := range members {
			if err := m.Tx.AddProjectMember(ctx, p.ID, id, m.Caller.Actor.ID, m.Now); err != nil {
				return err
			}
		}
	}
	return m.Emit(ctx, "project.created", store.Subject{Kind: "project", ID: p.ID, ProjectID: p.ID}, payload)
}
