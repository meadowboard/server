package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/store"
)

func (e *proposalsEnv) pushPreferences(t *testing.T, token string) map[string]bool {
	t.Helper()
	var out struct {
		Push map[string]bool `json:"push"`
	}
	if code := e.getJSON(t, "/v1/notifications/preferences", token, &out); code != http.StatusOK {
		t.Fatalf("preferences = %d", code)
	}
	return out.Push
}

func TestNotificationPreferences_DefaultsChangesAndEvent(t *testing.T) {
	env := newWatchEnv(t)
	defaults := map[string]bool{"mentioned": true, "assigned": true, "review_requested": true, "proposal_decided": false, "replied": true, "commented": false, "status_changed": false, "due_soon": true, "overdue": true, "project_update_posted": false,
		"change_set_waiting": true, "change_set_decided": true}
	if got := env.pushPreferences(t, env.reviewer); !maps.Equal(got, defaults) {
		t.Fatalf("defaults = %v", got)
	}

	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{"commented": true, "mentioned": false}}))
	want := maps.Clone(defaults)
	want["commented"], want["mentioned"] = true, false
	if got := env.pushPreferences(t, env.reviewer); !maps.Equal(got, want) {
		t.Fatalf("after the change = %v, want %v", got, want)
	}
	ev := env.lastEvent(t, "notification.preferences_changed")
	if ev.Visibility != store.VisibilityPerson || ev.Subject.Kind != "actor" || ev.Subject.ID != reviewerID {
		t.Fatalf("event = %+v", ev)
	}
	// Someone else keeps the defaults.
	if got := env.pushPreferences(t, env.token); !maps.Equal(got, defaults) {
		t.Fatalf("Ada's preferences = %v", got)
	}

	// The same choice again emits nothing.
	res := decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{"commented": true}}))
	if again := env.lastEvent(t, "notification.preferences_changed"); res.Status != "applied" || again.Seq != ev.Seq {
		t.Fatalf("repeat = %+v, event seq %d", res, again.Seq)
	}

	// Only the person sees the event, even as a guest.
	env.api.opts.Directory.(fakeDirectory)["role:"+reviewerAccount] = store.WorkspaceBySlug{Status: "guest"}
	countIn := func(token string) int {
		feed, _ := env.feed(t, token, 100)
		n := 0
		for _, s := range feed {
			if s == "notification.preferences_changed "+reviewerID {
				n++
			}
		}
		return n
	}
	if n := countIn(env.issue(t, reviewerID, "", "items:read")); n != 1 {
		t.Fatalf("the person sees %d preferences events", n)
	}
	if n := countIn(env.issue(t, testHumanID, "", "items:read", "members:read")); n != 0 {
		t.Fatalf("someone else sees %d preferences events", n)
	}
}

func TestNotificationPreferences_OnlyForPeople(t *testing.T) {
	env := newWatchEnv(t)
	assertProblem(t, env.get("/v1/notifications/preferences", "Bearer "+env.agent), 403, "permission.denied")
	assertProblem(t, env.as(t, env.agent, "setNotificationPreferences", map[string]any{"push": map[string]any{"commented": true}}), 403, "permission.denied")
	assertProblem(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{}}), 400, "mutation.args_invalid")
}

func (e *proposalsEnv) pushPausedUntil(t *testing.T, token string) *time.Time {
	t.Helper()
	var out struct {
		PushPausedUntil *time.Time `json:"push_paused_until"`
	}
	if code := e.getJSON(t, "/v1/notifications/preferences", token, &out); code != http.StatusOK {
		t.Fatalf("preferences = %d", code)
	}
	return out.PushPausedUntil
}

func TestNotificationPreferences_PausePushes(t *testing.T) {
	env := newWatchEnv(t)
	if got := env.pushPausedUntil(t, env.reviewer); got != nil {
		t.Fatalf("paused by default until %v", got)
	}
	until := env.clock.Now().Add(2 * time.Hour).UTC().Truncate(time.Second)
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": until}))
	if got := env.pushPausedUntil(t, env.reviewer); got == nil || !got.Equal(until) {
		t.Fatalf("paused until %v, want %v", got, until)
	}
	ev := env.lastEvent(t, "notification.preferences_changed")
	var payload struct {
		Push            map[string]bool `json:"push"`
		PushPausedUntil *time.Time      `json:"push_paused_until"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload.PushPausedUntil == nil ||
		!payload.PushPausedUntil.Equal(until) || len(payload.Push) == 0 {
		t.Fatalf("payload = %s, %v", ev.Payload, err)
	}
	// Someone else is not paused.
	if got := env.pushPausedUntil(t, env.token); got != nil {
		t.Fatalf("Ada paused until %v", got)
	}
	// Changing a reason keeps the pause, and the event says so.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push": map[string]any{"commented": true}}))
	if err := json.Unmarshal(env.lastEvent(t, "notification.preferences_changed").Payload, &payload); err != nil ||
		payload.PushPausedUntil == nil || !payload.PushPausedUntil.Equal(until) {
		t.Fatalf("payload after a reason change = %+v, %v", payload, err)
	}
	// The pause ends by itself.
	env.clock.Advance(3 * time.Hour)
	env.reviewer = env.issue(t, reviewerID, "", "items:read", "items:write", "comments:write")
	if got := env.pushPausedUntil(t, env.reviewer); got != nil {
		t.Fatalf("still paused until %v", got)
	}

	// null resumes at once; resuming when not paused changes nothing.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": env.clock.Now().Add(time.Hour)}))
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": nil}))
	if got := env.pushPausedUntil(t, env.reviewer); got != nil {
		t.Fatalf("paused after resuming, until %v", got)
	}
	resumed := env.lastEvent(t, "notification.preferences_changed")
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": nil}))
	if again := env.lastEvent(t, "notification.preferences_changed"); again.Seq != resumed.Seq {
		t.Fatalf("resuming twice emitted another event")
	}
	// A time in the past is not a pause.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": env.clock.Now().Add(-time.Minute)}))
	if got := env.pushPausedUntil(t, env.reviewer); got != nil {
		t.Fatalf("paused until a past time %v", got)
	}
}

func TestNotificationPreferences_NeedsSomethingToSet(t *testing.T) {
	env := newWatchEnv(t)
	assertProblem(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{}), 400, "mutation.args_invalid")
	assertProblem(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_paused_until": "tomorrow"}), 400, "mutation.args_invalid")
}

func (e *proposalsEnv) quietHours(t *testing.T, token string) *store.QuietHours {
	t.Helper()
	var out struct {
		PushQuietHours *store.QuietHours `json:"push_quiet_hours"`
	}
	if code := e.getJSON(t, "/v1/notifications/preferences", token, &out); code != http.StatusOK {
		t.Fatalf("preferences = %d", code)
	}
	return out.PushQuietHours
}

func TestNotificationPreferences_QuietHours(t *testing.T) {
	env := newWatchEnv(t)
	if got := env.quietHours(t, env.reviewer); got != nil {
		t.Fatalf("quiet hours by default: %+v", got)
	}
	night := map[string]any{"start": "22:00", "end": "07:00", "time_zone": "Europe/Prague"}
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_quiet_hours": night}))
	want := store.QuietHours{Start: "22:00", End: "07:00", TimeZone: "Europe/Prague"}
	if got := env.quietHours(t, env.reviewer); got == nil || *got != want {
		t.Fatalf("quiet hours = %+v", got)
	}
	ev := env.lastEvent(t, "notification.preferences_changed")
	var payload struct {
		PushQuietHours *store.QuietHours `json:"push_quiet_hours"`
	}
	if err := json.Unmarshal(ev.Payload, &payload); err != nil || payload.PushQuietHours == nil || *payload.PushQuietHours != want {
		t.Fatalf("payload = %s, %v", ev.Payload, err)
	}
	// The same window again changes nothing.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_quiet_hours": night}))
	if again := env.lastEvent(t, "notification.preferences_changed"); again.Seq != ev.Seq {
		t.Fatal("setting the same quiet hours emitted another event")
	}
	// Someone else has none.
	if got := env.quietHours(t, env.token); got != nil {
		t.Fatalf("Ada's quiet hours = %+v", got)
	}
	// null removes them.
	decodeResult(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_quiet_hours": nil}))
	if got := env.quietHours(t, env.reviewer); got != nil {
		t.Fatalf("quiet hours after removing = %+v", got)
	}

	for name, hours := range map[string]map[string]any{
		"unknown time zone": {"start": "22:00", "end": "07:00", "time_zone": "Mars/Olympus"},
		"local time zone":   {"start": "22:00", "end": "07:00", "time_zone": "Local"},
		"empty window":      {"start": "08:00", "end": "08:00", "time_zone": "Europe/Prague"},
	} {
		t.Run(name, func(t *testing.T) {
			assertProblem(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{"push_quiet_hours": hours}),
				422, "notifications.quiet_hours_invalid")
		})
	}
	assertProblem(t, env.as(t, env.reviewer, "setNotificationPreferences", map[string]any{
		"push_quiet_hours": map[string]any{"start": "25:00", "end": "07:00", "time_zone": "Europe/Prague"},
	}), 400, "mutation.args_invalid")
}
