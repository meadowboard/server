package api

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
	"github.com/meadowboard/server/internal/wire"
)

const (
	notifyComment1 = "0193a5e0-0000-7000-8000-00000000f7b1"
	notifyComment2 = "0193a5e0-0000-7000-8000-00000000f7b2"
	notifyComment3 = "0193a5e0-0000-7000-8000-00000000f7b3"
)

type notificationList struct {
	Notifications []wire.Notification `json:"notifications"`
	NextCursor    *string             `json:"next_cursor"`
}

// inboxReader returns a token for a person that may read every kind of
// event a notification can be about.
func (e *proposalsEnv) inboxReader(t *testing.T, actorID string) string {
	t.Helper()
	return e.issue(t, actorID, "", "items:read", "comments:read", "confidential:read")
}

// inbox returns "reason event-type" for each notification of the token's
// person, newest first.
func (e *proposalsEnv) inbox(t *testing.T, token, query string) []string {
	t.Helper()
	var list notificationList
	if code := e.getJSON(t, "/v1/notifications"+query, token, &list); code != http.StatusOK {
		t.Fatalf("list notifications = %d", code)
	}
	var out []string
	for _, n := range list.Notifications {
		out = append(out, n.Reason+" "+n.Event.Type)
	}
	return out
}

func (e *proposalsEnv) unread(t *testing.T, token string) int {
	t.Helper()
	var c struct {
		Unread int `json:"unread"`
	}
	if code := e.getJSON(t, "/v1/notifications/unread-count", token, &c); code != http.StatusOK {
		t.Fatalf("unread count = %d", code)
	}
	return c.Unread
}

func TestNotifications_RulesReasonsAndSelfChanges(t *testing.T) {
	env := newWatchEnv(t)
	grace := env.inboxReader(t, reviewerID)
	ada := env.inboxReader(t, testHumanID)

	// Grace comments, so she watches; Ada's status change notifies her,
	// and Ada nothing about her own change.
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "On it"}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	// Ada (the creator, a watcher) gets Grace's comment.
	if got := env.inbox(t, ada, ""); !slices.Equal(got, []string{"commented comment.created"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}

	// A mention wins over watching: one notification, reason mentioned.
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": notifyComment2, "item_id": item1, "body_md": "Thanks " + mention("Grace", reviewerID)}))
	decodeResult(t, env.send(t, "assign", map[string]any{"item_id": item1, "assignee_actor_id": reviewerID}))
	want := []string{"assigned item.updated", "mentioned comment.created", "status_changed item.updated"}
	if got := env.inbox(t, grace, ""); !slices.Equal(got, want) {
		t.Fatalf("Grace's inbox = %v, want %v", got, want)
	}
	if n := env.unread(t, grace); n != 3 {
		t.Fatalf("unread = %d", n)
	}

	// Each notification reached Grace's feed as notification.created, and
	// nobody else's.
	created := env.lastEvent(t, "notification.created")
	if created.Visibility != store.VisibilityPerson {
		t.Fatalf("notification.created = %+v", created)
	}
	countCreated := func(token string) int {
		feed, _ := env.feed(t, token, 100)
		return len(slices.DeleteFunc(feed, func(s string) bool { return !strings.HasPrefix(s, "notification.created ") }))
	}
	if n := countCreated(grace); n != 3 {
		t.Fatalf("Grace's feed has %d notification.created, want 3", n)
	}
	if n := countCreated(ada); n != 1 {
		t.Fatalf("Ada's feed has %d notification.created, want 1", n)
	}
	// The agent acting for Ada doesn't get hers.
	if n := countCreated(env.issue(t, testAgentID, testHumanID, "items:read", "comments:read")); n != 0 {
		t.Fatalf("the agent's feed has %d notification.created", n)
	}
}

func TestNotifications_ProposalsNotifyTheirPrincipal(t *testing.T) {
	env := newWatchEnv(t)
	ada := env.inboxReader(t, testHumanID)

	res := decodeResult(t, env.as(t, env.agent, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}
	decodeResult(t, env.as(t, env.reviewer, "approveProposal", map[string]any{"proposal_id": res.ProposalID}))
	// Ada is asked to review her agent's proposal and told it was decided.
	// The status change her agent made for her is not news to her.
	want := []string{"proposal_decided proposal.approved", "review_requested proposal.created"}
	if got := env.inbox(t, ada, ""); !slices.Equal(got, want) {
		t.Fatalf("Ada's inbox = %v, want %v", got, want)
	}
}

func TestNotifications_ProposalWithoutAHumanGoesToAdmins(t *testing.T) {
	env := newWatchEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	grace := env.inboxReader(t, reviewerID)
	solo := env.issue(t, testAgentID, "", "items:read", "items:propose")

	res := decodeResult(t, env.as(t, solo, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}, 1))
	if res.Status != "proposed" {
		t.Fatalf("result = %+v", res)
	}
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"review_requested proposal.created"}) {
		t.Fatalf("the admin's inbox = %v", got)
	}
}

// A person who can't see a confidential item gets no notification about
// it, and loses the ones they had when it becomes confidential.
func TestNotifications_ConfidentialItemsDontLeak(t *testing.T) {
	env := newWatchEnv(t)
	grace := env.inboxReader(t, reviewerID)
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "Watching"}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))
	if n := env.unread(t, grace); n != 1 {
		t.Fatalf("unread = %d", n)
	}

	decodeResult(t, env.send(t, "setConfidential", map[string]any{"item_id": item1, "confidential": true, "embargo_until": nil}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": notifyComment2, "item_id": item1, "body_md": "Secret " + mention("Grace", reviewerID)}))
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["todo"]}))
	if got := env.inbox(t, grace, ""); len(got) != 0 {
		t.Fatalf("Grace's inbox = %v, want nothing", got)
	}
	if n := env.unread(t, grace); n != 0 {
		t.Fatalf("unread = %d", n)
	}
	// The notification.created from before is hidden with its item too.
	feed, _ := env.feed(t, grace, 100)
	if slices.ContainsFunc(feed, func(s string) bool { return strings.HasPrefix(s, "notification.") }) {
		t.Fatalf("feed = %v", feed)
	}
	var rows int
	if err := env.db.InTx(t.Context(), func(tx *store.Tx) error {
		ids, err := tx.MarkNotificationsRead(t.Context(), reviewerID, nil, ptr(env.clock.Now()), env.clock.Now())
		rows = len(ids)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("Grace has %d stored notifications, want only the one from before", rows)
	}

	// With access granted, the earlier notification shows again.
	decodeResult(t, env.send(t, "grantItemAccess", map[string]any{"item_id": item1, "actor_id": reviewerID}))
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"status_changed item.updated"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestNotifications_ListPagingAndMarkRead(t *testing.T) {
	env := newWatchEnv(t)
	grace := env.inboxReader(t, reviewerID)
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "Hi"}))
	for i, c := range []string{notifyComment2, notifyComment3} {
		env.clock.Advance(time.Minute)
		decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": c, "item_id": item1, "body_md": fmt.Sprint("Reply ", i)}))
	}
	env.clock.Advance(time.Minute)
	decodeResult(t, env.send(t, "setStatus", map[string]any{"item_id": item1, "status_id": env.statuses["done"]}))

	// Pages, newest first.
	var page notificationList
	env.getJSON(t, "/v1/notifications?limit=2", grace, &page)
	if len(page.Notifications) != 2 || page.NextCursor == nil || page.Notifications[0].Event.Type != "item.updated" {
		t.Fatalf("first page = %+v", page)
	}
	first := page.Notifications
	env.getJSON(t, "/v1/notifications?limit=2&cursor="+*page.NextCursor, grace, &page)
	if len(page.Notifications) != 1 || page.NextCursor != nil {
		t.Fatalf("second page = %+v", page)
	}
	last := page.Notifications[0]
	if last.ItemID == nil || *last.ItemID != item1 || last.ReadAt != nil {
		t.Fatalf("notification = %+v", last)
	}

	// Marking by id tells only Grace, and ignores ids that aren't hers.
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"notification_ids": []string{first[0].ID, item1}}))
	read := env.lastEvent(t, "notification.read")
	if read.Subject.ID != first[0].ID || read.Visibility != store.VisibilityPerson {
		t.Fatalf("notification.read = %+v", read)
	}
	if n := env.unread(t, grace); n != 2 {
		t.Fatalf("unread = %d, want 2", n)
	}
	if got := env.inbox(t, grace, "?unread=true"); len(got) != 2 {
		t.Fatalf("unread list = %v", got)
	}
	// Everything up to a time.
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"up_to": env.clock.Now().Format(time.RFC3339Nano)}))
	if n := env.unread(t, grace); n != 0 {
		t.Fatalf("unread = %d", n)
	}
	// Nothing left to mark: applied, no event.
	before := env.lastEvent(t, "notification.read").Seq
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"up_to": env.clock.Now().Format(time.RFC3339Nano)}))
	if env.lastEvent(t, "notification.read").Seq != before {
		t.Fatal("marking nothing emitted an event")
	}

	// Marking unread again brings one back, tells only Grace, and ignores ids
	// that aren't hers or are unread already.
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsUnread", map[string]any{"notification_ids": []string{first[0].ID, item1}}))
	unread := env.lastEvent(t, "notification.unread")
	if unread.Subject.ID != first[0].ID || unread.Visibility != store.VisibilityPerson || !strings.Contains(string(unread.Payload), first[0].ID) {
		t.Fatalf("notification.unread = %+v %s", unread, unread.Payload)
	}
	if n := env.unread(t, grace); n != 1 {
		t.Fatalf("unread = %d, want 1", n)
	}
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsUnread", map[string]any{"notification_ids": []string{first[0].ID}}))
	if env.lastEvent(t, "notification.unread").Seq != unread.Seq {
		t.Fatal("marking an unread notification unread emitted an event")
	}
	assertProblem(t, env.as(t, env.reviewer, "markNotificationsUnread", map[string]any{}), 400, "mutation.args_invalid")

	// Archiving takes it out of the inbox and the count; restoring brings it back.
	inboxSize := len(env.inbox(t, grace, ""))
	decodeResult(t, env.as(t, env.reviewer, "archiveNotifications", map[string]any{"notification_ids": []string{first[0].ID, item1}}))
	archived := env.lastEvent(t, "notification.archived")
	if archived.Subject.ID != first[0].ID || archived.Visibility != store.VisibilityPerson || !strings.Contains(string(archived.Payload), `"archived_at"`) {
		t.Fatalf("notification.archived = %+v %s", archived, archived.Payload)
	}
	if got := env.inbox(t, grace, ""); len(got) != inboxSize-1 {
		t.Fatalf("inbox after archiving = %v", got)
	}
	if n := env.unread(t, grace); n != 0 {
		t.Fatalf("unread after archiving = %d, want 0", n)
	}
	decodeResult(t, env.as(t, env.reviewer, "archiveNotifications", map[string]any{"notification_ids": []string{first[0].ID}}))
	if env.lastEvent(t, "notification.archived").Seq != archived.Seq {
		t.Fatal("archiving an archived notification emitted an event")
	}
	decodeResult(t, env.as(t, env.reviewer, "unarchiveNotifications", map[string]any{"notification_ids": []string{first[0].ID}}))
	if ev := env.lastEvent(t, "notification.unarchived"); ev.Subject.ID != first[0].ID || ev.Visibility != store.VisibilityPerson {
		t.Fatalf("notification.unarchived = %+v", ev)
	}
	if got := env.inbox(t, grace, ""); len(got) != inboxSize {
		t.Fatalf("inbox after restoring = %v", got)
	}
	if n := env.unread(t, grace); n != 1 {
		t.Fatalf("unread after restoring = %d, want 1", n)
	}

	// Snoozing hides it until the time, when it is back unread; "mark all
	// read" skips it meanwhile, and unsnoozing brings it back early.
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"notification_ids": []string{first[0].ID}}))
	until := env.clock.Now().Add(time.Minute).UTC()
	decodeResult(t, env.as(t, env.reviewer, "snoozeNotifications", map[string]any{"notification_ids": []string{first[0].ID, item1}, "until": until.Format(time.RFC3339Nano)}))
	snoozed := env.lastEvent(t, "notification.snoozed")
	if snoozed.Subject.ID != first[0].ID || snoozed.Visibility != store.VisibilityPerson || !strings.Contains(string(snoozed.Payload), until.Format(time.RFC3339)) {
		t.Fatalf("notification.snoozed = %+v %s", snoozed, snoozed.Payload)
	}
	if got := env.inbox(t, grace, ""); len(got) != inboxSize-1 {
		t.Fatalf("inbox while snoozed = %v", got)
	}
	if n := env.unread(t, grace); n != 0 {
		t.Fatalf("unread while snoozed = %d, want 0", n)
	}
	decodeResult(t, env.as(t, env.reviewer, "snoozeNotifications", map[string]any{"notification_ids": []string{first[0].ID}, "until": until.Format(time.RFC3339Nano)}))
	if env.lastEvent(t, "notification.snoozed").Seq != snoozed.Seq {
		t.Fatal("snoozing again until the same time emitted an event")
	}
	decodeResult(t, env.as(t, env.reviewer, "markNotificationsRead", map[string]any{"up_to": env.clock.Now().Format(time.RFC3339Nano)}))
	env.clock.Advance(time.Minute)
	if got := env.inbox(t, grace, ""); len(got) != inboxSize {
		t.Fatalf("inbox after the snooze = %v", got)
	}
	if n := env.unread(t, grace); n != 1 {
		t.Fatalf("unread after the snooze = %d, want 1", n)
	}
	later := env.clock.Now().Add(time.Hour).Format(time.RFC3339Nano)
	decodeResult(t, env.as(t, env.reviewer, "snoozeNotifications", map[string]any{"notification_ids": []string{first[0].ID}, "until": later}))
	decodeResult(t, env.as(t, env.reviewer, "unsnoozeNotifications", map[string]any{"notification_ids": []string{first[0].ID}}))
	if ev := env.lastEvent(t, "notification.unsnoozed"); ev.Subject.ID != first[0].ID || ev.Visibility != store.VisibilityPerson {
		t.Fatalf("notification.unsnoozed = %+v", ev)
	}
	if got := env.inbox(t, grace, ""); len(got) != inboxSize {
		t.Fatalf("inbox after unsnoozing = %v", got)
	}
	for _, at := range []time.Time{env.clock.Now(), env.clock.Now().Add(91 * 24 * time.Hour)} {
		assertProblem(t, env.as(t, env.reviewer, "snoozeNotifications", map[string]any{"notification_ids": []string{first[0].ID}, "until": at.Format(time.RFC3339Nano)}), 400, "mutation.args_invalid")
	}

	assertProblem(t, env.get("/v1/notifications?unread=maybe", "Bearer "+grace), 400, "problem.bad_request")
}

func TestNotifications_OnlyForPeople(t *testing.T) {
	env := newWatchEnv(t)
	for _, path := range []string{"/v1/notifications", "/v1/notifications/unread-count"} {
		assertProblem(t, env.get(path, "Bearer "+env.agent), 403, "permission.denied")
	}
	assertProblem(t, env.as(t, env.agent, "markNotificationsRead", map[string]any{"up_to": env.clock.Now().Format(time.RFC3339)}), 403, "permission.denied")
	assertProblem(t, env.as(t, env.agent, "markNotificationsUnread", map[string]any{"notification_ids": []string{item1}}), 403, "permission.denied")
	assertProblem(t, env.as(t, env.agent, "archiveNotifications", map[string]any{"notification_ids": []string{item1}}), 403, "permission.denied")
	assertProblem(t, env.as(t, env.agent, "snoozeNotifications", map[string]any{"notification_ids": []string{item1}, "until": env.clock.Now().Add(time.Hour).Format(time.RFC3339)}), 403, "permission.denied")
}

func TestNotifications_ChangeSetsWaitingAndDecided(t *testing.T) {
	env := newWatchEnv(t)
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "admin"}
	env.api.opts.Directory.(fakeDirectory)["role:"+testHumanAccount] = store.WorkspaceBySlug{Status: "member"}
	// Change set events reach only tokens that may read change sets.
	ada := env.issue(t, testHumanID, "", "items:read", "config:propose")
	grace := env.issue(t, reviewerID, "", "items:read", "config:propose")
	adaDrafts := env.issue(t, testHumanID, "", "config:propose")
	graceApplies := env.issue(t, reviewerID, "", "config:propose", "projects:write")
	step := func(tz string) []any {
		return []any{map[string]any{"name": "updateWorkspaceSettings", "version": 1, "args": map[string]any{"fields": map[string]any{"timezone": tz}}}}
	}
	draft := func(token, id string) {
		t.Helper()
		decodeResult(t, env.as(t, token, "createChangeSet", map[string]any{"change_set_id": id, "title": "Plan in Prague", "steps": step("Europe/Prague")}))
	}
	csID := func(n int) string { return fmt.Sprintf("0193a5e0-0000-7000-8000-00000000c6%02d", n) }

	// A member's draft waits for the admins; the member hears nothing yet.
	draft(adaDrafts, csID(1))
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"change_set_waiting change_set.created"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
	if got := env.inbox(t, ada, ""); len(got) != 0 {
		t.Fatalf("Ada's inbox = %v", got)
	}
	var list notificationList
	env.getJSON(t, "/v1/notifications", grace, &list)
	if n := list.Notifications[0]; n.ItemID != nil || n.Event.Subject.Kind != "change_set" || n.Event.Subject.ID != csID(1) {
		t.Fatalf("notification = %+v", n)
	}

	// Applying it tells Ada, with the title in the event; Grace hears nothing of her own act.
	version, err := env.db.ConfigVersion(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if res := decodeResult(t, env.as(t, graceApplies, "applyChangeSet", map[string]any{"change_set_id": csID(1), "expected_config_version": version})); res.Status != "applied" {
		t.Fatalf("apply = %+v", res)
	}
	if got := env.inbox(t, ada, ""); !slices.Equal(got, []string{"change_set_decided change_set.applied"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}
	if ev := env.lastEvent(t, "change_set.applied"); !strings.Contains(string(ev.Payload), `"title": "Plan in Prague"`) {
		t.Fatalf("applied payload = %s", ev.Payload)
	}
	if got := env.inbox(t, grace, ""); len(got) != 1 {
		t.Fatalf("Grace's inbox = %v", got)
	}

	// Discarding her own draft is not news to Ada; an admin discarding it is.
	draft(adaDrafts, csID(2))
	decodeResult(t, env.as(t, adaDrafts, "discardChangeSet", map[string]any{"change_set_id": csID(2)}))
	draft(adaDrafts, csID(3))
	decodeResult(t, env.as(t, graceApplies, "discardChangeSet", map[string]any{"change_set_id": csID(3)}))
	if got := env.inbox(t, ada, ""); !slices.Equal(got, []string{"change_set_decided change_set.discarded", "change_set_decided change_set.applied"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}

	// Edits notify no one, and an admin's own drafts wait for no one.
	before := len(env.inbox(t, grace, ""))
	draft(adaDrafts, csID(4))
	decodeResult(t, env.as(t, adaDrafts, "updateChangeSet", map[string]any{"change_set_id": csID(4), "fields": map[string]any{"title": "Plan in Berlin"}}))
	draft(graceApplies, csID(5))
	if got := env.inbox(t, grace, ""); len(got) != before+1 || got[0] != "change_set_waiting change_set.created" {
		t.Fatalf("Grace's inbox = %v", got)
	}

	// The new reasons are pushed by default.
	var prefs struct {
		Push map[string]bool `json:"push"`
	}
	env.getJSON(t, "/v1/notifications/preferences", grace, &prefs)
	if !prefs.Push["change_set_waiting"] || !prefs.Push["change_set_decided"] {
		t.Fatalf("preferences = %v", prefs.Push)
	}
}

func TestNotifications_RepliesNotifyTheThread(t *testing.T) {
	env := newWatchEnv(t)
	grace := env.inboxReader(t, reviewerID)
	ada := env.inboxReader(t, testHumanID)

	// Grace asks; Ada's reply reaches Grace as a reply, not as a comment
	// on an item she watches.
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment1, "item_id": item1, "body_md": "Which release?"}))
	decodeResult(t, env.send(t, "addComment", map[string]any{"comment_id": notifyComment2, "item_id": item1, "parent_comment_id": notifyComment1, "body_md": "The next one"}))
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"replied comment.created"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
	// Grace's own reply reaches Ada, who took part in the thread, as a
	// reply; Ada's first notification (Grace's question) was a comment.
	decodeResult(t, env.as(t, env.reviewer, "addComment", map[string]any{"comment_id": notifyComment3, "item_id": item1, "parent_comment_id": notifyComment1, "body_md": "Thanks"}))
	if got := env.inbox(t, ada, ""); !slices.Equal(got, []string{"replied comment.created", "commented comment.created"}) {
		t.Fatalf("Ada's inbox = %v", got)
	}
	if got := env.inbox(t, grace, ""); len(got) != 1 {
		t.Fatalf("Grace was notified of her own reply: %v", got)
	}
}

func TestNotifications_ProjectUpdatesReachLeadAndMembers(t *testing.T) {
	env := newWatchEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read", "items:write", "comments:write", "confidential:read")
	grace := env.inboxReader(t, reviewerID)
	ada := env.inboxReader(t, testHumanID)
	post := func(id string) {
		t.Helper()
		decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": id, "project_id": newProject, "health": "on_track", "body_md": "Going well."}))
	}

	// Grace neither leads nor belongs to the project: nothing.
	post(update1)
	if got := env.inbox(t, grace, ""); len(got) != 0 {
		t.Fatalf("Grace's inbox = %v", got)
	}
	// As its lead she hears about the next update, and Ada never about
	// her own.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"lead_actor_id": reviewerID}}))
	post(update2)
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"project_update_posted project_update.posted"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}
	if got := env.inbox(t, ada, ""); len(got) != 0 {
		t.Fatalf("Ada's inbox = %v", got)
	}
	var list notificationList
	env.getJSON(t, "/v1/notifications", grace, &list)
	if n := list.Notifications[0]; n.ItemID != nil || n.Event.Subject.Kind != "project_update" || n.Event.Subject.ID != update2 {
		t.Fatalf("notification = %+v", n)
	}
	// A member who isn't the lead is told too, once.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"lead_actor_id": nil}}))
	if err := env.db.InTx(context.Background(), func(tx *store.Tx) error {
		_, err := tx.AddProjectMemberIfMissing(context.Background(), newProject, reviewerID, testHumanID, env.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}
	post(update3)
	if got := env.inbox(t, grace, ""); len(got) != 2 {
		t.Fatalf("Grace's inbox = %v", got)
	}
}

func TestNotifications_FollowingProjects(t *testing.T) {
	env := newWatchEnv(t)
	env.token = env.issue(t, testHumanID, "", "projects:read", "projects:write", "items:read", "items:write", "comments:write", "confidential:read")
	graceSession := env.issue(t, reviewerID, "", "projects:read", "items:read")
	grace := env.inboxReader(t, reviewerID)
	following := func(token string) bool {
		t.Helper()
		var d projectDetailJSON
		if code := env.getJSON(t, "/v1/projects/"+newProject, token, &d); code != http.StatusOK || d.Following == nil {
			t.Fatalf("GET project = %d, following = %v", code, d.Following)
		}
		return *d.Following
	}
	post := func(id string) {
		t.Helper()
		decodeResult(t, env.send(t, "postProjectUpdate", map[string]any{"update_id": id, "project_id": newProject, "health": "on_track", "body_md": "Fine."}))
	}

	// Grace neither leads nor belongs to the project, but follows it.
	if following(graceSession) {
		t.Fatal("Grace follows before choosing to")
	}
	res := decodeResult(t, env.as(t, graceSession, "followProject", map[string]any{"project_id": newProject}))
	ev := env.lastEvent(t, "project.follow_changed")
	if ev.Seq != res.Seq || ev.Visibility != store.VisibilityPerson || ev.Subject.ID != newProject || string(ev.Payload) != `{"following": true}` {
		t.Fatalf("project.follow_changed = %+v %s", ev, ev.Payload)
	}
	if again := decodeResult(t, env.as(t, graceSession, "followProject", map[string]any{"project_id": newProject})); again.Seq != res.Seq {
		t.Fatalf("repeat = %+v", again)
	}
	if !following(graceSession) {
		t.Fatal("Grace doesn't follow after followProject")
	}
	post(update1)
	if got := env.inbox(t, grace, ""); !slices.Equal(got, []string{"project_update_posted project_update.posted"}) {
		t.Fatalf("Grace's inbox = %v", got)
	}

	// As the lead she follows automatically, unless she unfollowed.
	decodeResult(t, env.send(t, "updateProject", map[string]any{"project_id": newProject, "fields": map[string]any{"lead_actor_id": reviewerID}}))
	decodeResult(t, env.as(t, graceSession, "unfollowProject", map[string]any{"project_id": newProject}))
	if following(graceSession) {
		t.Fatal("the lead still follows after unfollowProject")
	}
	post(update2)
	if got := env.inbox(t, grace, ""); len(got) != 1 {
		t.Fatalf("Grace's inbox after unfollowing = %v", got)
	}

	// Agents can't follow, and a missing project is not found.
	env.n++
	if rec := env.mutate(t, env.issue(t, testAgentID, testHumanID, "projects:read"), map[string]any{"client_mutation_id": mutationID(env.n),
		"name": "followProject", "version": 1, "args": map[string]any{"project_id": newProject}}); rec.Code != http.StatusForbidden {
		t.Fatalf("agent follow = %d %s", rec.Code, rec.Body)
	}
	assertProblem(t, env.as(t, graceSession, "followProject", map[string]any{"project_id": otherProj}), 404, "project.not_found")
}
