package api

import (
	"maps"
	"net/http"
	"testing"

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
	defaults := map[string]bool{"mentioned": true, "assigned": true, "review_requested": true, "proposal_decided": false, "commented": false, "status_changed": false,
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
