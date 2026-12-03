// Package clientmeta fetches OAuth client ID metadata documents: a client
// whose client_id is an https URL publishes its metadata at that URL
// (specs/auth.md, Clients).
package clientmeta

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meadowboard/server/internal/netguard"
)

// Limits from specs/auth.md.
const (
	MaxURLLength = 2048
	maxBytes     = 5 << 10
	fetchTimeout = 5 * time.Second
	// MaxAge is the longest a document is cached, whatever its
	// Cache-Control says.
	MaxAge = 24 * time.Hour
	// DefaultAge is how long a document without max-age is cached.
	DefaultAge = time.Hour
	maxEntries = 1000
)

// ErrInvalid is returned for a URL that can't be a client ID, or a
// document that can't be fetched or doesn't describe that client.
var ErrInvalid = errors.New("clientmeta: invalid client metadata document")

// Document is the metadata the server uses. Other fields are ignored.
type Document struct {
	ClientID                string   `json:"client_id"`
	ClientName              string   `json:"client_name"`
	ClientURI               string   `json:"client_uri"`
	LogoURI                 string   `json:"logo_uri"`
	RedirectURIs            []string `json:"redirect_uris"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
}

// IsClientIDURL reports whether s has the form of a client ID URL: https,
// with a host and a path, and no user info, query, fragment, or dot
// segments.
func IsClientIDURL(s string) bool {
	if len(s) > MaxURLLength || !strings.HasPrefix(s, "https://") || strings.ContainsAny(s, "?#\\") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Opaque != "" {
		return false
	}
	if u.Path == "" || u.Path == "/" {
		return false
	}
	for seg := range strings.SplitSeq(u.EscapedPath(), "/") {
		if seg == "." || seg == ".." || strings.EqualFold(seg, "%2e") || strings.EqualFold(seg, "%2e%2e") {
			return false
		}
	}
	return true
}

// Fetcher fetches documents and caches them. The zero value is ready to
// use and connects only to public addresses.
type Fetcher struct {
	// Client makes the requests; nil means netguard.Client with a
	// 5-second timeout.
	Client *http.Client

	once   sync.Once
	mu     sync.Mutex
	client *http.Client
	cache  map[string]entry
}

type entry struct {
	doc     Document
	expires time.Time
}

// Fetch returns the document at id, from the cache when it is fresh
// there. Any failure, including a network error, returns an error
// wrapping ErrInvalid.
func (f *Fetcher) Fetch(ctx context.Context, id string, now time.Time) (Document, error) {
	if !IsClientIDURL(id) {
		return Document{}, ErrInvalid
	}
	f.once.Do(func() {
		f.client = f.Client
		if f.client == nil {
			f.client = netguard.Client(fetchTimeout)
		}
		f.cache = map[string]entry{}
	})
	f.mu.Lock()
	if e, ok := f.cache[id]; ok && now.Before(e.expires) {
		f.mu.Unlock()
		return e.doc, nil
	}
	f.mu.Unlock()

	doc, age, err := f.fetch(ctx, id)
	if err != nil {
		return Document{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if age > 0 {
		f.mu.Lock()
		if len(f.cache) >= maxEntries {
			for k, e := range f.cache {
				if !now.Before(e.expires) {
					delete(f.cache, k)
				}
			}
			if len(f.cache) >= maxEntries {
				clear(f.cache)
			}
		}
		f.cache[id] = entry{doc: doc, expires: now.Add(age)}
		f.mu.Unlock()
	}
	return doc, nil
}

func (f *Fetcher) fetch(ctx context.Context, id string) (Document, time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id, nil)
	if err != nil {
		return Document{}, 0, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return Document{}, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Document{}, 0, fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	if mt, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || (mt != "application/json" && !strings.HasSuffix(mt, "+json")) {
		return Document{}, 0, errors.New("the document is not JSON")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return Document{}, 0, err
	}
	if len(body) > maxBytes {
		return Document{}, 0, errors.New("the document is too large")
	}
	var doc Document
	if err := json.Unmarshal(body, &doc); err != nil {
		return Document{}, 0, fmt.Errorf("the document is not valid JSON: %w", err)
	}
	if doc.ClientID != id {
		return Document{}, 0, errors.New("the document's client_id is not its URL")
	}
	return doc, cacheAge(resp.Header.Get("Cache-Control")), nil
}

// cacheAge reads how long a response may be cached: its max-age, at most
// MaxAge, DefaultAge without one, and zero for no-store or no-cache.
func cacheAge(cc string) time.Duration {
	age := DefaultAge
	for d := range strings.SplitSeq(cc, ",") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), "=")
		switch strings.ToLower(name) {
		case "no-store", "no-cache":
			return 0
		case "max-age":
			n, err := strconv.Atoi(strings.Trim(value, `"`))
			if err != nil || n < 0 {
				return 0
			}
			age = time.Duration(min(int64(n), int64(MaxAge/time.Second))) * time.Second
		}
	}
	return age
}
