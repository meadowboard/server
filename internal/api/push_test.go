package api

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/push"
)

// asPerson calls a push handler as a human signed in with a session,
// which tokens can't stand in for.
func (e *proposalsEnv) asPerson(t *testing.T, actorID string, handler http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	actor, err := e.db.GetActor(context.Background(), actorID)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if i := strings.LastIndex(path, "/"); method == http.MethodDelete {
		req.SetPathValue("subscriptionId", path[i+1:])
	}
	ctx := context.WithValue(req.Context(), workspaceKey{}, Workspace{DB: e.db})
	ctx = context.WithValue(ctx, principalKey{}, Principal{Actor: actor, OnBehalfOfID: actorID, Role: "member", AllScopes: true})
	rec := httptest.NewRecorder()
	handler(rec, req.WithContext(ctx))
	return rec
}

func subscriptionBody(t *testing.T, endpoint, label string) string {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{
		"channel": "web_push",
		"web_push": map[string]any{"endpoint": endpoint, "expirationTime": nil, "keys": map[string]any{
			"p256dh": base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()),
			"auth":   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		}},
		"device_label": label,
	})
	return string(b)
}

func newPushEnv(t *testing.T) *proposalsEnv {
	t.Helper()
	env := newProposalsEnv(t)
	key, err := push.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	if env.api.opts.VAPID, err = push.ParseVAPID(key, "mailto:ops@example.org"); err != nil {
		t.Fatal(err)
	}
	return env
}

func TestPush_RegisterListAndRemoveDevices(t *testing.T) {
	env := newPushEnv(t)
	var key struct {
		Key string `json:"key"`
	}
	if code := env.getJSON(t, "/v1/push/vapid-public-key", env.token, &key); code != http.StatusOK || key.Key != env.api.opts.VAPID.PublicKey() {
		t.Fatalf("vapid key = %d %q", code, key.Key)
	}

	const endpoint = "https://push.example.org/send/abc"
	rec := env.asPerson(t, testHumanID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions", subscriptionBody(t, endpoint, "Firefox on Linux"))
	var first pushSubscriptionJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil || rec.Code != http.StatusCreated || first.Channel != "web_push" || first.DeviceLabel == nil || *first.DeviceLabel != "Firefox on Linux" {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}

	// The same endpoint again keeps its id; from another person it moves
	// to them, because a browser profile has one endpoint.
	rec = env.asPerson(t, testHumanID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions", subscriptionBody(t, endpoint, "Firefox"))
	var again pushSubscriptionJSON
	_ = json.Unmarshal(rec.Body.Bytes(), &again)
	if again.ID != first.ID || *again.DeviceLabel != "Firefox" {
		t.Fatalf("re-register = %s", rec.Body)
	}
	list := func(actorID string) []pushSubscriptionJSON {
		var out struct {
			Subscriptions []pushSubscriptionJSON `json:"subscriptions"`
		}
		rec := env.asPerson(t, actorID, env.api.listPushSubscriptions, http.MethodGet, "/v1/push-subscriptions", "")
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("list = %d %s", rec.Code, rec.Body)
		}
		return out.Subscriptions
	}
	if got := list(testHumanID); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("list = %+v", got)
	}
	env.asPerson(t, reviewerID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions", subscriptionBody(t, endpoint, "Shared laptop"))
	if got := list(testHumanID); len(got) != 0 {
		t.Fatalf("previous owner still has %+v", got)
	}
	if got := list(reviewerID); len(got) != 1 || got[0].ID != first.ID {
		t.Fatalf("new owner's list = %+v", got)
	}

	// Only the owner can remove it.
	assertProblem(t, env.asPerson(t, testHumanID, env.api.deletePushSubscription, http.MethodDelete, "/v1/push-subscriptions/"+first.ID, ""), 404, "push.subscription_not_found")
	if rec := env.asPerson(t, reviewerID, env.api.deletePushSubscription, http.MethodDelete, "/v1/push-subscriptions/"+first.ID, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if got := list(reviewerID); len(got) != 0 {
		t.Fatalf("after delete = %+v", got)
	}
}

func TestPush_RejectsBadSubscriptions(t *testing.T) {
	env := newPushEnv(t)
	create := func(body string) *httptest.ResponseRecorder {
		return env.asPerson(t, testHumanID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions", body)
	}
	assertProblem(t, create(subscriptionBody(t, "http://push.example.org/x", "")), 400, "problem.bad_request")
	assertProblem(t, create(subscriptionBody(t, "https://push.example.org/"+strings.Repeat("x", 2100), "")), 400, "problem.bad_request")
	assertProblem(t, create(`{"channel":"apns","web_push":{"endpoint":"https://push.example.org/x","keys":{"p256dh":"x","auth":"y"}}}`), 400, "problem.bad_request")
	bad := strings.Replace(subscriptionBody(t, "https://push.example.org/x", ""), `"auth":"AAAAAAAAAAAAAAAAAAAAAA"`, `"auth":"AAAA"`, 1)
	assertProblem(t, create(bad), 422, "push.subscription_invalid")
}

func TestPush_NeedsASessionAndAConfiguredKey(t *testing.T) {
	env := newPushEnv(t)
	body := subscriptionBody(t, "https://push.example.org/x", "")
	for _, token := range []string{env.token, env.agent} {
		req := httptest.NewRequest(http.MethodPost, "/v1/push-subscriptions", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		env.api.ServeHTTP(rec, req)
		assertProblem(t, rec, 403, "permission.denied")
		assertProblem(t, env.get("/v1/push-subscriptions", "Bearer "+token), 403, "permission.denied")
	}

	env.api.opts.VAPID = nil
	assertProblem(t, env.get("/v1/push/vapid-public-key", "Bearer "+env.token), 404, "push.not_configured")
	assertProblem(t, env.asPerson(t, testHumanID, env.api.createPushSubscription, http.MethodPost, "/v1/push-subscriptions", body), 404, "push.not_configured")
}
