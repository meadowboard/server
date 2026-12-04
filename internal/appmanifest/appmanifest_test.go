package appmanifest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/meadowboard/server/internal/spec"
)

func TestFetch(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.json":
			_, _ = w.Write([]byte(`{"id":"x"}`))
		case "/big.json":
			_, _ = w.Write([]byte(strings.Repeat(" ", MaxBytes+1)))
		case "/moved":
			http.Redirect(w, r, "/ok.json", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &Fetcher{Client: srv.Client()}
	if body, err := f.Fetch(t.Context(), srv.URL+"/ok.json"); err != nil || string(body) != `{"id":"x"}` {
		t.Fatalf("ok = %q, %v", body, err)
	}
	if body, err := f.Fetch(t.Context(), srv.URL+"/moved"); err != nil || string(body) != `{"id":"x"}` {
		t.Fatalf("a redirect is followed: %q, %v", body, err)
	}
	for _, u := range []string{srv.URL + "/big.json", srv.URL + "/missing", "http://example.com/m.json", "https://user@example.com/m.json"} {
		if _, err := f.Fetch(t.Context(), u); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s: err = %v, want ErrUnreachable", u, err)
		}
	}
	// The default client refuses loopback addresses.
	if _, err := (&Fetcher{}).Fetch(t.Context(), srv.URL+"/ok.json"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("loopback: err = %v", err)
	}
}

func TestParse(t *testing.T) {
	cat, err := spec.Mutations()
	if err != nil {
		t.Fatal(err)
	}
	manifest := func(extra string) string {
		return `{"manifest_version":1,"id":"com.example.files","name_key":"app.name","publisher":{"name":"Example","url":"https://example.com","contact":"apps@example.com"},
			"version":"1.0.0","license":"MIT","base_url":"https://files.example.com/app/","locales":["en"],"scopes":["items:read"]` + extra + `}`
	}
	const manifestURL = "https://files.example.com/app/manifest.json"
	m, err := Parse(cat, []byte(manifest(`,"events":["item.created"],"webhook":{"url":"/hooks"}`)), manifestURL)
	if err != nil || m.ID != "com.example.files" || m.WebhookURL() != "https://files.example.com/hooks" || len(m.Events) != 1 {
		t.Fatalf("manifest = %+v, %v", m, err)
	}
	m, err = Parse(cat, []byte(manifest(`,"redirect_uris":["/app/callback","https://files.example.com/other/cb?x=1"]`)), manifestURL)
	if err != nil || strings.Join(m.AbsoluteRedirectURIs(), " ") != "https://files.example.com/app/callback https://files.example.com/other/cb?x=1" {
		t.Fatalf("redirect URIs = %v, %v", m.AbsoluteRedirectURIs(), err)
	}
	for name, tc := range map[string]struct{ manifest, url, detail string }{
		"unknown manifest version": {strings.Replace(manifest(""), `"manifest_version":1`, `"manifest_version":2`, 1), manifestURL, "/manifest_version"},
		"no en locale":             {strings.Replace(manifest(""), `["en"]`, `["de"]`, 1), manifestURL, "/locales/0"},
		"unknown field":            {manifest(`,"colour":"red"`), manifestURL, "/colour"},
		"other host":               {manifest(""), "https://evil.example.com/manifest.json", "/base_url"},
		"plain webhook":            {manifest(`,"webhook":{"url":"http://files.example.com/hook"}`), manifestURL, "/webhook/url"},
		"tool schema not object": {manifest(`,"mcp_tool_prefix":"files","mcp_tools":[{"name":"find","description_key":"tools.find","input_schema":{"type":"string"},"endpoint":"/find"}]`),
			manifestURL, "/mcp_tools/0/input_schema"},
		"redirect to another host": {manifest(`,"redirect_uris":["https://evil.example.com/cb"]`), manifestURL, "/redirect_uris"},
		"redirect with a fragment": {manifest(`,"redirect_uris":["/cb#x"]`), manifestURL, "/redirect_uris"},
		"redirect with user info":  {manifest(`,"redirect_uris":["https://u@files.example.com/cb"]`), manifestURL, "/redirect_uris"},
		"redirect over plain http": {manifest(`,"redirect_uris":["http://files.example.com/cb"]`), manifestURL, "/redirect_uris/0"},
		"no redirect URIs":         {manifest(`,"redirect_uris":[]`), manifestURL, "/redirect_uris"},
		"tools without prefix": {manifest(`,"mcp_tools":[{"name":"find","description_key":"tools.find","input_schema":{"type":"object"},"endpoint":"/find"}]`),
			manifestURL, ""},
	} {
		_, err := Parse(cat, []byte(tc.manifest), tc.url)
		var ie *InvalidError
		if !errors.As(err, &ie) || (tc.detail != "" && ie.Detail != tc.detail) {
			t.Errorf("%s: err = %v, want detail %q", name, err, tc.detail)
		}
	}
}
