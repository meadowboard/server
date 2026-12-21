package api

import (
	"encoding/json"
	"testing"
	"time"
)

func (e *proposalsEnv) claim(t *testing.T) (holder *string, expires *time.Time) {
	t.Helper()
	var it struct {
		Item struct {
			ClaimedBy *string    `json:"claimed_by_actor_id"`
			Expires   *time.Time `json:"claim_expires_at"`
		} `json:"item"`
	}
	if err := json.Unmarshal(e.get("/v1/items/"+item1, "Bearer "+e.token).Body.Bytes(), &it); err != nil {
		t.Fatal(err)
	}
	return it.Item.ClaimedBy, it.Item.Expires
}

func TestClaims(t *testing.T) {
	env := newProposalsEnv(t)
	start := env.clock.Now()

	// An agent below auto autonomy claims directly: claims are never proposed.
	res := decodeResult(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": item1}))
	if res.Status != "applied" {
		t.Fatalf("claim = %+v", res)
	}
	holder, expires := env.claim(t)
	if holder == nil || *holder != testAgentID || expires == nil || !expires.Equal(start.Add(30*time.Minute)) {
		t.Fatalf("claim = %v until %v", holder, expires)
	}
	var p struct {
		Changes map[string]struct{ From, To any } `json:"changes"`
	}
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if p.Changes["claimed_by_actor_id"].To != testAgentID || p.Changes["claim_expires_at"].From != nil {
		t.Fatalf("payload = %+v", p)
	}

	// Someone else can't take it while it holds.
	assertProblem(t, env.as(t, env.reviewer, "claimItem", map[string]any{"item_id": item1}), 422, "item.claimed")

	// The holder renews with a longer lease; only the expiry changes.
	env.clock.Advance(10 * time.Minute)
	decodeResult(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": item1, "lease_minutes": 60}))
	if _, expires = env.claim(t); !expires.Equal(start.Add(70 * time.Minute)) {
		t.Fatalf("renewed until %v", expires)
	}
	p.Changes = nil
	_ = json.Unmarshal(env.lastEvent(t, "item.updated").Payload, &p)
	if _, ok := p.Changes["claimed_by_actor_id"]; ok || len(p.Changes) != 1 {
		t.Fatalf("renewal payload = %+v", p)
	}

	// A person takes the item back from the agent.
	decodeResult(t, env.as(t, env.reviewer, "releaseClaim", map[string]any{"item_id": item1}))
	if holder, expires = env.claim(t); holder != nil || expires != nil {
		t.Fatalf("after release = %v until %v", holder, expires)
	}
	seq := env.lastEvent(t, "item.updated").Seq
	decodeResult(t, env.as(t, env.reviewer, "releaseClaim", map[string]any{"item_id": item1}))
	if env.lastEvent(t, "item.updated").Seq != seq {
		t.Fatal("releasing an unclaimed item recorded an event")
	}

	// The person claims it; the agent can't release it, but can take it
	// once the claim has lapsed.
	decodeResult(t, env.as(t, env.reviewer, "claimItem", map[string]any{"item_id": item1, "lease_minutes": 5}))
	assertProblem(t, env.as(t, env.agent, "releaseClaim", map[string]any{"item_id": item1}), 422, "item.claimed")
	env.clock.Advance(6 * time.Minute)
	decodeResult(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": item1}))
	if holder, _ = env.claim(t); holder == nil || *holder != testAgentID {
		t.Fatalf("holder = %v", holder)
	}

	assertProblem(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": item1, "lease_minutes": 241}), 400, "mutation.args_invalid")
	assertProblem(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": "0193a5e0-0000-7000-8000-00000000fbff"}), 404, "item.not_found")
	decodeResult(t, env.send(t, "archiveItem", map[string]any{"item_id": item1}))
	assertProblem(t, env.as(t, env.agent, "claimItem", map[string]any{"item_id": item1}), 400, "item.archived")
}
