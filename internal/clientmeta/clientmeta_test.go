package clientmeta

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestIsClientIDURL(t *testing.T) {
	for s, want := range map[string]bool{
		"https://app.example/oauth/client.json":                    true,
		"https://app.example:8443/client":                          true,
		"https://app.example":                                      false,
		"https://app.example/":                                     false,
		"http://app.example/client":                                false,
		"https://user@app.example/client":                          false,
		"https://app.example/client?x=1":                           false,
		"https://app.example/client#x":                             false,
		"https://app.example/a/../client":                          false,
		"https://app.example/a/./client":                           false,
		"https://app.example/a/%2E%2E/client":                      false,
		"https:app.example/client":                                 false,
		"9b7a3c2e-0000-7000-8000-000000000000":                     false,
		"https://app.example/" + strings.Repeat("a", MaxURLLength): false,
	} {
		if got := IsClientIDURL(s); got != want {
			t.Errorf("IsClientIDURL(%q) = %v, want %v", s, got, want)
		}
	}
}

func TestCacheAge(t *testing.T) {
	for cc, want := range map[string]time.Duration{
		"":                       DefaultAge,
		"max-age=60":             time.Minute,
		"public, max-age=600000": MaxAge,
		"no-store":               0,
		"max-age=60, no-cache":   0,
		"max-age=x":              0,
	} {
		if got := cacheAge(cc); got != want {
			t.Errorf("cacheAge(%q) = %v, want %v", cc, got, want)
		}
	}
}

// server serves a document at /client and counts the requests.
func server(t *testing.T, handler func(w http.ResponseWriter, id string)) (*Fetcher, string, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	var id string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/client" {
			http.NotFound(w, r)
			return
		}
		handler(w, id)
	}))
	t.Cleanup(srv.Close)
	id = srv.URL + "/client"
	return &Fetcher{Client: srv.Client()}, id, &hits
}

func TestFetch(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f, id, hits := server(t, func(w http.ResponseWriter, id string) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=120")
		_, _ = fmt.Fprintf(w, `{"client_id":%q,"client_name":"Desk","redirect_uris":["http://127.0.0.1/cb"],"extra":1}`, id)
	})
	doc, err := f.Fetch(t.Context(), id, now)
	if err != nil {
		t.Fatal(err)
	}
	if doc.ClientName != "Desk" || len(doc.RedirectURIs) != 1 || doc.ClientID != id {
		t.Fatalf("Fetch = %+v", doc)
	}
	if _, err := f.Fetch(t.Context(), id, now.Add(time.Minute)); err != nil || hits.Load() != 1 {
		t.Fatalf("second Fetch: err %v, %d requests, want the cached document", err, hits.Load())
	}
	if _, err := f.Fetch(t.Context(), id, now.Add(2*time.Minute)); err != nil || hits.Load() != 2 {
		t.Fatalf("Fetch after max-age: err %v, %d requests, want a new request", err, hits.Load())
	}
}

func TestFetch_Invalid(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for name, handler := range map[string]func(w http.ResponseWriter, id string){
		"other client_id": func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"client_id":"https://evil.example/client","client_name":"x","redirect_uris":["https://evil.example/cb"]}`)
		},
		"not json": func(w http.ResponseWriter, id string) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprintf(w, `{"client_id":%q}`, id)
		},
		"too large": func(w http.ResponseWriter, id string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"client_id":%q,"client_name":%q}`, id, strings.Repeat("a", maxBytes))
		},
		"error status": func(w http.ResponseWriter, _ string) { w.WriteHeader(http.StatusNotFound) },
		"redirect": func(w http.ResponseWriter, _ string) {
			w.Header().Set("Location", "https://other.example/client")
			w.WriteHeader(http.StatusFound)
		},
		"broken json": func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"client_id":`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, id, _ := server(t, handler)
			if _, err := f.Fetch(t.Context(), id, now); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Fetch = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestFetch_RefusesPrivateAddresses(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("the server connected to a loopback address")
	}))
	defer srv.Close()
	var f Fetcher // the default client
	if _, err := f.Fetch(t.Context(), srv.URL+"/client", time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Fetch = %v, want ErrInvalid", err)
	}
}
