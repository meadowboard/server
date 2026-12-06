package api

import (
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meadowboard/server/internal/domain"
)

// RateLimits are the per-actor limits of specs/api-conventions.md, per
// minute. Zero disables a limit.
type RateLimits struct {
	Requests  int
	Mutations int
	Assistant int // setup assistant requests per person
}

// maxBuckets bounds the memory a limit uses; full buckets are dropped
// when it is reached.
const maxBuckets = 100_000

// bucket is a token bucket that refills evenly over a minute.
type bucket struct {
	tokens float64
	at     time.Time
}

// limit is one named limit, such as requests per minute.
type limit struct {
	name    string
	perMin  float64
	mu      sync.Mutex
	buckets map[string]*bucket
}

func newLimit(name string, perMin int) *limit {
	return &limit{name: name, perMin: float64(perMin), buckets: map[string]*bucket{}}
}

// take removes one token from key's bucket. It returns whether it could,
// the tokens left, and how long until the next token.
func (l *limit) take(key string, now time.Time) (ok bool, left int, wait time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rate := l.perMin / 60 // tokens per second
	b, found := l.buckets[key]
	if !found {
		if len(l.buckets) >= maxBuckets {
			l.prune(now)
		}
		b = &bucket{tokens: l.perMin, at: now}
		l.buckets[key] = b
	}
	if elapsed := now.Sub(b.at).Seconds(); elapsed > 0 {
		b.tokens = math.Min(l.perMin, b.tokens+elapsed*rate)
	}
	b.at = now
	if b.tokens >= 1 {
		b.tokens--
		ok = true
	}
	if b.tokens < 1 {
		wait = time.Duration((1 - b.tokens) / rate * float64(time.Second))
	}
	return ok, int(b.tokens), wait
}

// prune drops buckets that are full again, which hold no state worth
// keeping. The caller holds l.mu.
func (l *limit) prune(now time.Time) {
	for k, b := range l.buckets {
		if b.tokens+now.Sub(b.at).Seconds()*l.perMin/60 >= l.perMin {
			delete(l.buckets, k)
		}
	}
}

// rateLimiter holds the request and mutation limits of one API.
type rateLimiter struct {
	metrics   *Metrics // counts answered 429s; may be nil
	clock     domain.Clock
	requests  *limit
	mutations *limit
	// registrations limits OAuth client registrations per client IP
	// address (specs/auth.md).
	registrations *limit
	assistant     *limit

	// running holds the people with a setup assistant request in flight
	// (specs/assistant.md, Limits).
	runningMu sync.Mutex
	running   map[string]bool
}

func newRateLimiter(clock domain.Clock, rl RateLimits) *rateLimiter {
	return &rateLimiter{clock: clock, requests: newLimit("requests", rl.Requests), mutations: newLimit("mutations", rl.Mutations),
		registrations: newLimit("registrations", registrationsPerMinute), assistant: newLimit("assistant", rl.Assistant),
		running: map[string]bool{}}
}

// forRequest returns the limits an authenticated request counts against
// (specs/api-conventions.md, Rate limits).
func (rl *rateLimiter) forRequest(r *http.Request, p Principal) []*limit {
	limits := []*limit{rl.requests}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/mutations" {
		limits = append(limits, rl.mutations)
	}
	if r.Method == http.MethodPost && r.URL.Path == "/v1/assistant/setup" && p.Actor.Kind == "human" {
		limits = append(limits, rl.assistant)
	}
	return limits
}

// assistantRetryAfter is the Retry-After of a request refused because the
// same person has one in flight.
const assistantRetryAfter = 5

// startOne marks key as running and returns a function that ends it, or
// answers 429 and returns nil when key is already running.
func (rl *rateLimiter) startOne(w http.ResponseWriter, r *http.Request, msgs Messages, l *limit, key string) func() {
	rl.runningMu.Lock()
	defer rl.runningMu.Unlock()
	if rl.running[key] {
		w.Header().Set("Retry-After", strconv.Itoa(assistantRetryAfter))
		rl.metrics.limited(l.name)
		writeProblem(w, r, msgs, http.StatusTooManyRequests, "problem.rate_limited")
		return nil
	}
	rl.running[key] = true
	return func() {
		rl.runningMu.Lock()
		defer rl.runningMu.Unlock()
		delete(rl.running, key)
	}
}

// allow takes a token from each limit for key, sets the RateLimit headers
// for the limit closest to running out and, when one is exhausted, answers
// 429 and returns false. Nothing is taken from a limit after the first
// that is exhausted.
func (rl *rateLimiter) allow(w http.ResponseWriter, r *http.Request, msgs Messages, key string, limits ...*limit) bool {
	now := rl.clock.Now()
	var closest *limit
	closestLeft, closestWait := 0, time.Duration(0)
	for _, l := range limits {
		if l.perMin <= 0 {
			continue // disabled
		}
		ok, left, wait := l.take(key, now)
		if closest == nil || float64(left)/l.perMin < float64(closestLeft)/closest.perMin {
			closest, closestLeft, closestWait = l, left, wait
		}
		if !ok {
			closest, closestLeft, closestWait = l, 0, wait
			setRateLimitHeaders(w, closest, closestLeft, closestWait)
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			rl.metrics.limited(l.name)
			writeProblem(w, r, msgs, http.StatusTooManyRequests, "problem.rate_limited")
			return false
		}
	}
	if closest != nil {
		setRateLimitHeaders(w, closest, closestLeft, closestWait)
	}
	return true
}

// setRateLimitHeaders writes the headers of draft-ietf-httpapi-ratelimit-headers.
func setRateLimitHeaders(w http.ResponseWriter, l *limit, left int, wait time.Duration) {
	w.Header().Set("RateLimit-Policy", fmt.Sprintf(`"%s";q=%d;w=60`, l.name, int(l.perMin)))
	w.Header().Set("RateLimit", fmt.Sprintf(`"%s";r=%d;t=%d`, l.name, left, int(math.Ceil(wait.Seconds()))))
}

// clientIP returns the address unauthenticated requests are limited by.
func (a *API) clientIP(r *http.Request) string {
	return clientAddr(r.RemoteAddr, r.Header.Values("X-Forwarded-For"), a.opts.TrustedProxies)
}

// clientAddr finds the client's address as specs/operations.md describes:
// the peer's address, unless the peer is a trusted proxy, in which case the
// X-Forwarded-For entries are read from right to left, skipping trusted
// proxies, and the first other address is the client. An entry that is not
// an IP address stops the walk at the last address read.
func clientAddr(remoteAddr string, forwardedFor []string, trusted []netip.Prefix) string {
	peer, err := netip.ParseAddrPort(remoteAddr)
	var addr netip.Addr
	if err == nil {
		addr = peer.Addr().Unmap()
	} else if addr, err = netip.ParseAddr(remoteAddr); err != nil {
		return remoteAddr
	}
	if !isTrusted(addr, trusted) {
		return addr.String()
	}
	var hops []string
	for _, v := range forwardedFor {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		addr = hop.Unmap()
		if !isTrusted(addr, trusted) {
			break
		}
	}
	return addr.String()
}

func isTrusted(a netip.Addr, trusted []netip.Prefix) bool {
	for _, p := range trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
